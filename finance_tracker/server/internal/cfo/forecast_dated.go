package cfo

import (
	"database/sql"
	"fmt"
	"time"

	"ft/internal/goals"
	"ft/internal/insights"
	"ft/internal/ledger"
	"ft/internal/merchant"
	"ft/internal/money"
	"ft/internal/plan"
)

// datedOpts is how the two forecasts differ on dated items.
type datedOpts struct {
	// taxMonth: the month income tax is paid in. The declaration and the
	// payment are due 1 May, so both forecasts take it out in April.
	taxMonth int
	// plannedByTag: planned one-offs still to pay, by tag. A goal carrying
	// the tag is added only for what they don't cover (plan forecast).
	plannedByTag map[string]money.Cents
	// taxPlanned: tax years whose income tax is a planned one-off already,
	// so the automatic estimate stays out.
	taxPlanned map[int]bool
	// linkedMonthly: monthly (non-fund) spending lines; a goal linked to one
	// is paid by its monthly amount and isn't added again.
	linkedMonthly map[int64]bool
	// datePlanned: the history forecast has no lines to carry planned
	// one-offs, so a trip goal's still-to-pay ones (the Italy balance in
	// January, the ferry in February) are dated in their own months, as
	// part of the goal; plannedByTag then leaves only the rest for its date.
	datePlanned []plan.PlannedItem
}

// datedItems are what has a date in the horizon: yearly and quarterly bills
// on their next dates (monthly ones are in the month's spending already),
// once-a-year costs, the income tax estimate and goals in their month.
// covered says a bill is already in the month's figures and is left out.
// Returns the items by month, how much of them is one-off sized a year (so
// the history forecast's one-off allowance doesn't count them twice), and
// the goals with no date in the horizon.
func datedItems(d *sql.DB, txs []ledger.Tx, now time.Time, horizonEnd string, covered func(*ledger.Tx) bool, o datedOpts, sc *Scenario) (map[string][]ForecastItem, money.Cents, []ForecastItem) {
	thisM := now.Format("2006-01")
	dated := map[string][]ForecastItem{}
	var datedOneOffs money.Cents // dated bills big enough to be one-offs: don't count them twice
	if rec, _, err := insights.RecurringCosts(d, txs, now); err == nil {
		for _, r := range rec {
			if (r.Kind != "" && r.Kind != "bill") || (r.Cadence != "yearly" && r.Cadence != "quarterly") || r.Next == "" {
				continue
			}
			if covered(&ledger.Tx{Kind: "expense", Category: r.Category, Merchant: r.Merchant}) {
				continue
			}
			step := 12
			if r.Cadence == "quarterly" {
				step = 3
			}
			next, err := time.Parse("2006-01-02", r.Next)
			if err != nil {
				continue
			}
			for ; next.Format("2006-01-02") <= horizonEnd; next = next.AddDate(0, step, 0) {
				m := next.Format("2006-01")
				dated[m] = append(dated[m], ForecastItem{Label: r.Merchant, Kind: "bill", Amount: r.Amount})
			}
			if r.Amount >= plan.OneOff {
				datedOneOffs += r.Amount * money.Cents(12/step)
			}
		}
	}
	// Once-a-year costs (the car service every October) in their month,
	// unless a recurring bill already put them there.
	billed := map[string]bool{}
	for _, items := range dated {
		for _, it := range items {
			billed[merchant.Fold(it.Label)] = true
		}
	}
	for _, y := range insights.DetectYearly(txs, now, covered) {
		if billed[merchant.Fold(y.Merchant)] {
			continue
		}
		next, err := time.Parse("2006-01", y.Next)
		if err != nil {
			continue
		}
		for ; next.Format("2006-01-02") <= horizonEnd; next = next.AddDate(1, 0, 0) {
			m := next.Format("2006-01")
			dated[m] = append(dated[m], ForecastItem{Label: y.Merchant, Kind: "yearly", Amount: y.Typical})
		}
		datedOneOffs += y.Typical
	}
	// Income tax settled with the declaration (the 25% bracket, interest and
	// gains above their exemptions, less a 3rd-pillar refund).
	for _, y := range []int{now.Year() - 1, now.Year()} {
		if o.taxPlanned[y] {
			continue
		}
		tx, err := Tax(d, y, now)
		if err != nil || tx.Due-tx.Refund == 0 {
			continue
		}
		// A refund (the 3rd-pillar relief beating the tax due) comes after
		// the declaration, never before: May at the earliest.
		mon := o.taxMonth
		if tx.Due-tx.Refund < 0 {
			mon = max(mon, 5)
		}
		m := fmt.Sprintf("%d-%02d", y+1, mon)
		if m < thisM || m+"-01" > horizonEnd {
			continue
		}
		dated[m] = append(dated[m], ForecastItem{Label: fmt.Sprintf("Income tax %d (estimate)", y), Kind: "tax", Amount: tx.Due - tx.Refund})
	}
	skip := map[int64]bool{}
	if sc != nil {
		for _, id := range sc.SkipGoals {
			skip[id] = true
		}
	}
	var unscheduled []ForecastItem
	if gs, err := goals.ListAt(d, now); err == nil {
		for _, g := range gs {
			left := g.Target - g.Spent
			if g.Tag != "" {
				left -= o.plannedByTag[g.Tag]
			}
			if g.Status != "active" || left <= 0 || skip[g.ID] || o.linkedMonthly[g.FundingLineID] {
				continue
			}
			if g.TargetDate == "" || g.TargetDate > horizonEnd {
				unscheduled = append(unscheduled, ForecastItem{ID: g.ID, Label: g.Name, Kind: "goal", Month: monthOf(g.TargetDate), Amount: left})
				continue
			}
			m := g.TargetDate[:7]
			if m < thisM {
				m = thisM
			}
			dated[m] = append(dated[m], ForecastItem{ID: g.ID, Label: g.Name, Kind: "goal", Amount: left})
		}
		for _, g := range gs {
			if g.Status != "active" || g.Tag == "" || skip[g.ID] || o.linkedMonthly[g.FundingLineID] {
				continue
			}
			for _, p := range o.datePlanned {
				m := p.Month()
				if p.Status != "planned" || m < thisM || m+"-01" > horizonEnd || !hasTag(p.Tags, g.Tag) {
					continue
				}
				dated[m] = append(dated[m], ForecastItem{ID: g.ID, Label: g.Name + ": " + p.Label, Kind: "goal", Amount: p.Amount})
			}
		}
	}
	return dated, datedOneOffs, unscheduled
}
