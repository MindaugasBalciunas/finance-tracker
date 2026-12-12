package cfo

import (
	"fmt"
	"time"

	"ft/internal/ledger"
	"ft/internal/merchant"
	"ft/internal/money"
	"ft/internal/plan"
)

// Unplanned extras: the plan projects only what its lines say, and real
// months bring more — a trip, a €769 car bill, a birthday dinner — that no
// line expected. Backtested from six month-ends (May–Oct 2026) against what
// was really spent, the plan forecast came out €713 a month short. Adding
// half of its average miss over the past year beat it on every measure:
// bias −€189, the next month's miss €808 → €670, the six-month total miss
// €3,020 → €659, the worst fifth of months €1,080 → €707. The full miss,
// the median, trimmed means and a six-month window all did worse.

// extrasMonths is how many complete months the miss is averaged over, and
// extrasMinMonths how many with spending it needs before it says anything.
const (
	extrasMonths    = 12
	extrasMinMonths = 6
)

// unplannedExtras is half the average month, over the last twelve complete
// ones, of what was really spent outside the fixed lines less what the
// plan's own lines (month) give for that month — never below zero. What the
// forecast dates on its own is left out: income tax, and the yearly and
// quarterly bills no line covers (datedBills, by merchant) — a €600 yearly
// insurance would otherwise land in its month and add €25 to every month
// too. Refunds come off, as the savings rate counts them (all of them: one
// for a fixed or tax payment is rare and small). Past wish-list purchases
// stay in: they were real spending no line planned.
// It also returns each month's miss, for the forecast's range (band).
func unplannedExtras(txs []ledger.Tx, lines []plan.Budget, datedBills map[string]bool, now time.Time, month func(string) ForecastMonth) (ForecastLine, []money.Cents) {
	thisM := now.Format("2006-01")
	from := time.Date(now.Year(), now.Month()-extrasMonths, 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
	fixed := func(t *ledger.Tx) bool {
		for _, b := range lines {
			if b.Kind == "fixed" && b.Matches(t) {
				return true
			}
		}
		return false
	}
	actual := map[string]money.Cents{}
	for i := range txs {
		t := &txs[i]
		m := t.Date[:7]
		if m < from || m >= thisM {
			continue
		}
		switch {
		case t.Kind == "expense" && !fixed(t) && !isTax(t.Category) && !(t.Merchant != "" && datedBills[merchant.Fold(t.Merchant)]):
			actual[m] += t.Amount
		case t.Kind == "income" && ledger.Top(t.Category) == "refunds":
			actual[m] -= t.Amount
		}
	}
	var miss money.Cents
	var misses []money.Cents
	n := 0
	for mt := time.Date(now.Year(), now.Month()-extrasMonths, 1, 0, 0, 0, 0, time.UTC); mt.Format("2006-01") < thisM; mt = mt.AddDate(0, 1, 0) {
		m := mt.Format("2006-01")
		a, ok := actual[m]
		if !ok {
			continue // nothing recorded that month: no evidence either way
		}
		pm := month(m)
		miss += a - pm.Spending - pm.Other
		misses = append(misses, a-pm.Spending-pm.Other)
		n++
	}
	if n < extrasMinMonths {
		return ForecastLine{}, nil
	}
	// Half of it: past months measured against today's lines look worse than
	// the months ahead turn out (the lines were raised where they ran over),
	// and the full miss over-corrected by €334 a month in the backtest.
	avg := miss / money.Cents(n) / 2
	if avg <= 0 {
		return ForecastLine{}, misses
	}
	return ForecastLine{Name: "Unplanned extras", Kind: "other", Amount: avg,
		Source: fmt.Sprintf("history: half of the %s a month real months ran over the plan (last %d months)", eurN(miss/money.Cents(n)), n)}, misses
}

func isTax(cat string) bool {
	return cat == "finance.taxes" || len(cat) > 14 && cat[:14] == "finance.taxes."
}
