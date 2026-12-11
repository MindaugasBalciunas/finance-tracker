package cfo

import (
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"ft/internal/insights"
	"ft/internal/ledger"
	"ft/internal/merchant"
	"ft/internal/money"
	"ft/internal/plan"
	"ft/internal/wealth"
)

// The plan forecast projects cash from the same budget lines the Plan page
// shows, month by month with their steps: the alimony rising in January,
// the ETF going to €1,340 in June, the mortgage re-priced after its rate
// reset. The history forecast (ForecastFrom) repeated this month's plan and
// modelled spending from averages, so it showed a different year from the
// plan the owner had just written down.

// ForecastLine is one amount in a plan month and where it comes from, so
// the screen and the AI can say why a number is what it is.
type ForecastLine struct {
	Name   string      `json:"name"`
	Kind   string      `json:"kind"` // fixed | saving | spending | other
	Amount money.Cents `json:"amount"`
	Source string      `json:"source"` // "line", "step from 2027-06", "loan reset", "line × 0.85 usage", "history"
}

// LineCompare puts a spending line's plan beside what it really took.
type LineCompare struct {
	Name    string      `json:"name"`
	Plan    money.Cents `json:"plan"`    // a month on average over the horizon
	History money.Cents `json:"history"` // a month on average over the last 12 complete months
	Diff    money.Cents `json:"diff"`    // plan − history: negative = the plan is tighter than the past
}

// PlanOptions tune the plan forecast; the zero value is the normal one.
type PlanOptions struct {
	// NoUsage takes every spending line at its full limit (for checking the
	// plan against a hand-made sheet that does the same).
	NoUsage bool
	// NoExtras leaves out the unplanned extras (the plan's usual miss).
	NoExtras bool
}

const (
	usageMin    = 0.6
	usageMax    = 1.0
	usageMonths = 6
)

// UsageFactor is how much of a non-fund line's limit really goes, from its
// last complete months: spent ÷ limit, kept to 0.6–1.0. Health spent €36 of
// €100 in November — leaving the full €100 in the forecast made every month
// look tighter than it is. A line with no limit in those months counts in
// full.
func UsageFactor(cells []plan.MonthCell, before string) float64 {
	var spent, limit money.Cents
	n := 0
	for i := len(cells) - 1; i >= 0 && n < usageMonths; i-- {
		c := cells[i]
		if c.Month >= before || c.Budget <= 0 {
			continue
		}
		spent += max(0, c.Spent)
		limit += c.Budget
		n++
	}
	if limit <= 0 {
		return usageMax
	}
	return min(usageMax, max(usageMin, spent.Float()/limit.Float()))
}

// PlanForecast projects horizon months from the plan. Scenario changes
// work as in ForecastFrom; everyday_pct scales the spending lines and the
// spending no line covers.
func PlanForecast(d *sql.DB, now time.Time, horizon int, sc *Scenario, o PlanOptions) (*Forecast, error) {
	if horizon <= 0 || horizon > 36 {
		horizon = 12
	}
	book, err := wealth.LoadBook(d)
	if err != nil {
		return nil, err
	}
	txs, err := ledger.All(d, ledger.Filter{})
	if err != nil {
		return nil, err
	}
	cats, _ := ledger.CategoryMap(d)
	settings := plan.LoadSettings(d)
	thisM := now.Format("2006-01")
	cur, err := BudgetReport(d, thisM, now)
	if err != nil {
		return nil, err
	}
	var active []plan.Budget
	for _, l := range cur.Lines {
		active = append(active, l.Budget)
	}
	covered := func(t *ledger.Tx) bool {
		for _, b := range active {
			if b.Matches(t) {
				return true
			}
		}
		return false
	}

	f := &Forecast{Mode: "plan", Start: thisM, Months: []ForecastMonth{}}
	f.Cash = book.SnapshotAt(now.Format("2006-01-02"), false).ByGroup["cash"]
	f.Floor = insights.ComputeFI(txs, cats, book, settings, now).Emergency.Target

	horizonEnd := time.Date(now.Year(), now.Month()+time.Month(horizon)+1, 0, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	// Planned one-offs still to pay, by tag: a goal they belong to (the
	// Italy trip's balance, lessons and rental, all tagged with its trip)
	// is added only for what they don't cover — they come out on their
	// lines already, and €2,972 was counted twice in March. And a planned
	// income tax payment replaces the automatic estimate.
	txByID := map[int64]*ledger.Tx{}
	for i := range txs {
		txByID[txs[i].ID] = &txs[i]
	}
	byTag := map[string]money.Cents{}
	taxPlanned := map[int]bool{}
	for _, l := range cur.Lines {
		for _, p := range l.PlannedItems {
			if p.Status == "skipped" {
				continue
			}
			for _, tag := range p.Tags {
				switch {
				case p.Status == "planned" && p.Month() >= thisM:
					byTag[tag] += p.Amount
				case p.Status == "matched":
					// Paid by payments without the tag (matched by the shop):
					// gone from cash but not in the goal's spent — count them.
					for _, id := range p.MatchedTxIDs {
						if t := txByID[id]; t != nil && !hasTag(t.Tags, tag) {
							byTag[tag] += t.Amount
						}
					}
				}
			}
			// The income tax itself: category finance.taxes, due with the
			// declaration (April–May). Property or car tax at other times,
			// or anything uncategorised, leaves the estimate in.
			if m := p.Month(); p.Category == "finance.taxes" && len(m) == 7 && (m[5:] == "04" || m[5:] == "05") {
				y, _ := strconv.Atoi(m[:4])
				taxPlanned[y-1] = true
			}
		}
	}
	// A goal linked to a line that isn't a fund is paid by that line's
	// monthly amount, already in each month: it isn't added again.
	linkedMonthly := map[int64]bool{}
	for _, l := range cur.Lines {
		if l.Kind == "spending" && !l.Fund {
			linkedMonthly[l.ID] = true
		}
	}
	dated, _, unscheduled := datedItems(d, txs, now, horizonEnd, covered, datedOpts{taxMonth: 4, plannedByTag: byTag, taxPlanned: taxPlanned, linkedMonthly: linkedMonthly}, sc)
	f.Unscheduled = unscheduled
	if sc != nil {
		for _, p := range sc.Purchases {
			if p.Amount > 0 && p.Month != "" {
				dated[p.Month] = append(dated[p.Month], ForecastItem{Label: p.Label, Kind: "purchase", Amount: p.Amount})
			}
		}
	}

	loan := loanReset(cur.Lines, wealth.Loans(book, txs, now), thisM)
	other := uncovered(txs, covered, now)
	for i := range other {
		if c, ok := cats[other[i].Name]; ok && c.Name != "" {
			other[i].Name = c.Name
		}
	}
	var otherTotal money.Cents
	for _, c := range other {
		otherTotal += c.Amount
	}
	// A fund's money leaves cash only when it is spent: through its planned
	// one-offs, and its usual unplanned spending — the median month of the
	// last twelve, without trips and payments already matched to a planned
	// one-off, at most the line's amount. What it puts aside stays in cash
	// until then: counting Travel's €650 a month as spent took €1,680 too
	// much out by March.
	fundRegular, fundSpentNow := fundUsual(cur.Lines, txs, now)
	usage := map[int64]float64{}
	for _, l := range cur.Lines {
		usage[l.ID] = usageMax
		// Not on a seasonal line: its last six months are another season —
		// summer's 0.60 cut February's heating to €243.
		if l.Kind == "spending" && !l.FundIn(thisM) && !o.NoUsage && l.Season == nil {
			usage[l.ID] = UsageFactor(l.History, thisM)
		}
	}

	incomeFor := func(m string) money.Cents {
		if settings.IncomeMode == "gross" {
			if g := settings.GrossFor(m); g > 0 {
				return plan.LTNetSalary(g, settings.MonthlyDeductions)
			}
		}
		return cur.IncomeBase
	}
	scOn := func(m string) bool { return sc != nil && (sc.From == "" || m >= sc.From) }

	// The plan's usual miss, added to every month once it is known (below):
	// while it is worked out, month() runs without it.
	var extras ForecastLine

	// One month of the plan, in full. The first month takes off what is
	// already done of it below.
	month := func(m string) ForecastMonth {
		fm := ForecastMonth{Month: m, Income: incomeFor(m), Lines: []ForecastLine{}}
		for _, l := range cur.Lines {
			b := l.Budget
			amt := b.MonthlyShare(b.AmountFor(m))
			src := stepSource(b, thisM, m)
			switch b.Kind {
			case "fixed":
				if loan.line == b.ID && m >= loan.from {
					amt += loan.extra
					src = "loan reset"
				}
			case "spending":
				if b.FundIn(m) {
					usual := min(fundRegular[b.ID], b.MonthlyShare(b.BaseFor(m)))
					amt = money.FromFloat(usual.Float() * b.Weight(m))
					src = fmt.Sprintf("fund: usual unplanned %s", eurN(usual))
					if w := b.Weight(m); w != 1 {
						src += fmt.Sprintf(" × %.2f season", w)
					}
				} else if u := usage[b.ID]; u < 1 {
					amt = money.FromFloat(amt.Float() * u)
					src += fmt.Sprintf(" × %.2f usage", u)
				}
			}
			// Planned one-offs this month, at their full amount.
			if b.Kind != "saving" {
				var names []string
				// A matched one (paid this month) counts at what it cost;
				// month 0 then takes off what is done, payment included.
				// In full, a yearly line's too: its twelfths are its usual
				// spending, the one-off lands in its month.
				for _, p := range plan.ItemsIn(b.PlannedItems, b.ID, m) {
					amt += p.Counted()
					names = append(names, p.Label)
				}
				if len(names) > 0 {
					src += " + planned: " + strings.Join(names, ", ")
				}
			}
			switch b.Kind {
			case "fixed":
				fm.Fixed += amt
			case "saving":
				fm.Saving += amt
			case "spending":
				fm.Spending += amt
			}
			fm.Lines = append(fm.Lines, ForecastLine{Name: b.Name, Kind: b.Kind, Amount: amt, Source: src})
		}
		for _, c := range other {
			fm.Lines = append(fm.Lines, c)
		}
		fm.Other = otherTotal
		if extras.Amount > 0 {
			fm.Lines = append(fm.Lines, extras)
			fm.Other += extras.Amount
		}
		if scOn(m) {
			if sc.Gross > 0 {
				fm.Income = plan.LTNetSalary(sc.Gross, settings.MonthlyDeductions)
			}
			if sc.Income != nil {
				fm.Income = money.FromFloat(*sc.Income)
			}
		}
		fm.Dated = dated[m]
		return fm
	}

	if !o.NoExtras {
		// Yearly and quarterly bills the forecast dates on their own (no line
		// covers them) are left out of the miss, or they'd count twice.
		datedBills := map[string]bool{}
		for _, items := range dated {
			for _, it := range items {
				if f := merchant.Fold(it.Label); f != "" && (it.Kind == "bill" || it.Kind == "yearly") {
					datedBills[f] = true
				}
			}
		}
		extras = unplannedExtras(txs, active, datedBills, now, month)
	}

	cash := f.Cash
	dim := time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	restShare := float64(dim-now.Day()) / float64(dim)
	f.Lowest, f.LowestOn = cash, thisM
	for i := 0; i < horizon; i++ {
		m := time.Date(now.Year(), now.Month()+time.Month(i), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
		fm := month(m)
		if i == 1 {
			f.Assumed = Assumptions{Income: fm.Income, Fixed: fm.Fixed, Saving: fm.Saving, Spending: fm.Spending, Other: fm.Other}
			if settings.IncomeMode == "gross" {
				f.Assumed.Gross = settings.GrossFor(m)
			}
		}
		if i == 0 {
			// What is still to come this month: the plan less what is done.
			// Pay counted in this month that is in already is in today's cash.
			if !scOn(m) || (sc.Gross == 0 && sc.Income == nil) {
				fm.Income = cur.IncomeBase
			}
			fm.Income = max(0, fm.Income-cur.IncomeActual)
			// Each line less what it has taken so far this month, so the
			// month's breakdown adds up to its totals.
			var fixed, saving, spending money.Cents
			for j, l := range cur.Lines {
				left := max(0, fm.Lines[j].Amount-max(0, l.MonthSpent))
				if l.MonthSpent > 0 {
					fm.Lines[j].Source += fmt.Sprintf(", less %s done", eurN(min(l.MonthSpent, fm.Lines[j].Amount)))
				}
				if l.Kind == "spending" && l.FundIn(m) {
					// A fund: its usual month less the usual kind of spending
					// done, plus its planned one-offs not paid yet — trip
					// spending this month doesn't use up an unpaid one-off.
					usual := money.FromFloat(min(fundRegular[l.ID], l.Budget.MonthlyShare(l.BaseFor(m))).Float() * l.Weight(m))
					left = max(0, usual-fundSpentNow[l.ID])
					for _, p := range plan.ItemsIn(l.PlannedItems, l.ID, m) {
						if p.Status == "planned" {
							left += p.Amount
						}
					}
				}
				fm.Lines[j].Amount = left
				switch l.Kind {
				case "fixed":
					fixed += left
				case "saving":
					saving += left
				case "spending":
					spending += left
				}
			}
			fm.Fixed = fixed
			if !scOn(m) || sc.Saving == nil {
				fm.Saving = saving
			}
			fm.Spending = spending
			fm.Other = 0
			for j := len(cur.Lines); j < len(fm.Lines); j++ {
				fm.Lines[j].Amount = money.FromFloat(fm.Lines[j].Amount.Float() * restShare)
				fm.Lines[j].Source += ", rest of the month"
				fm.Other += fm.Lines[j].Amount
			}
		}
		if scOn(m) {
			// The what-if's spending and saving, on the lines too, so a
			// month's breakdown still adds up to its totals.
			if sc.EverydayPct != 0 {
				k := 1 + sc.EverydayPct/100
				fm.Spending, fm.Other = 0, 0
				for j := range fm.Lines {
					x := &fm.Lines[j]
					if x.Kind != "spending" && x.Kind != "other" {
						continue
					}
					x.Amount = money.FromFloat(x.Amount.Float() * k)
					x.Source += fmt.Sprintf(", what-if %+.0f%%", sc.EverydayPct)
					if x.Kind == "spending" {
						fm.Spending += x.Amount
					} else {
						fm.Other += x.Amount
					}
				}
			}
			if sc.Saving != nil {
				fm.Saving = money.FromFloat(*sc.Saving)
				if i == 0 {
					fm.Saving = max(0, fm.Saving-max(0, cur.SavedActual))
				}
				kept := []ForecastLine{}
				for _, x := range fm.Lines {
					if x.Kind != "saving" {
						kept = append(kept, x)
					}
				}
				fm.Lines = append(kept, ForecastLine{Name: "Saving & investing", Kind: "saving", Amount: fm.Saving, Source: "what-if"})
			}
		}
		fm.Net = fm.Income - fm.Fixed - fm.Saving - fm.Spending - fm.Other
		for _, it := range fm.Dated {
			fm.Net -= it.Amount
		}
		cash += fm.Net
		fm.End = cash
		f.Invested += fm.Saving
		if cash < f.Lowest {
			f.Lowest, f.LowestOn = cash, m
		}
		if f.BelowFloor == "" && f.Floor > 0 && cash < f.Floor {
			f.BelowFloor = m
		}
		if f.Negative == "" && cash < 0 {
			f.Negative = m
		}
		f.Months = append(f.Months, fm)
	}
	if horizon == 1 {
		f.Assumed = Assumptions{Income: f.Months[0].Income, Fixed: f.Months[0].Fixed, Saving: f.Months[0].Saving, Spending: f.Months[0].Spending, Other: f.Months[0].Other}
	}
	sort.SliceStable(f.Unscheduled, func(i, j int) bool { return f.Unscheduled[i].Amount > f.Unscheduled[j].Amount })
	// Last month's report holds the 12 complete months before this one.
	last := time.Date(now.Year(), now.Month()-1, 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
	prev := plan.Compute(active, txs, last, now, settings)
	if sc != nil {
		return f, nil // the comparison by line is the baseline's
	}
	f.Compare = compareLines(f, cur.Lines, prev.Lines, otherTotal, txs, covered, now)
	return f, nil
}

// stepSource names where a line's amount in month m comes from: a step
// the owner planned after this month, or the line as it stands.
func stepSource(b plan.Budget, thisM, m string) string {
	if b.Overridden(m) {
		return "this month only"
	}
	src := "line"
	for _, s := range b.Steps {
		if !s.Override && s.FromMonth > thisM && s.FromMonth <= m {
			src = "step from " + s.FromMonth
		}
	}
	if w := b.Weight(m); w != 1 {
		src += fmt.Sprintf(" × %.2f season", w)
	}
	return src
}

// loanReset: the extra a month the loan line pays once the rate resets,
// from the month after the reset. Only when the loan has an expected base
// rate and the owner hasn't priced the reset into the line with a step of
// their own (a step from the reset month on wins).
type loanResetAdj struct {
	line  int64
	from  string
	extra money.Cents
}

func loanReset(lines []plan.Line, loans []wealth.LoanView, thisM string) loanResetAdj {
	var line *plan.Budget
	for i := range lines {
		b := &lines[i].Budget
		if b.Kind == "fixed" && b.Matches(&ledger.Tx{Kind: "transfer", Category: "transfer.debt"}) {
			line = b
			break
		}
	}
	if line == nil {
		return loanResetAdj{}
	}
	for _, l := range loans {
		dt := l.Details
		if dt.ForecastBaseRate <= 0 || len(dt.RateResetDate) < 7 || dt.RateResetDate[:7] < thisM {
			continue
		}
		from, pay, ok := wealth.PaymentAfterReset(l, dt.ForecastBaseRate)
		if !ok {
			continue
		}
		// The owner's own pricing of the reset: a step from the reset month
		// to the first re-priced payment. A later step (an overpayment in
		// 2029) doesn't cancel the reset.
		for _, s := range line.Steps {
			if s.FromMonth >= dt.RateResetDate[:7] && s.FromMonth <= from {
				return loanResetAdj{}
			}
		}
		old := money.FromFloat(dt.MonthlyPayment)
		if old <= 0 {
			old = money.FromFloat(wealth.Annuity(l.Balance.Float(), l.Rate, l.MonthsLeft))
		}
		return loanResetAdj{line: line.ID, from: from, extra: pay - old}
	}
	return loanResetAdj{}
}

// uncovered is the spending no budget line covers, by top-level category:
// the median month of the last 12 complete ones (not the average, so one
// big month doesn't set the level), leaving out single payments of €250 or
// more that sit above the category's 90th percentile.
func uncovered(txs []ledger.Tx, covered func(*ledger.Tx) bool, now time.Time) []ForecastLine {
	thisM := now.Format("2006-01")
	from := time.Date(now.Year(), now.Month()-12, 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
	byCat := map[string][]*ledger.Tx{}
	for i := range txs {
		t := &txs[i]
		m := t.Date[:7]
		if t.Kind != "expense" || m < from || m >= thisM || covered(t) {
			continue
		}
		c := ledger.Top(t.Category)
		byCat[c] = append(byCat[c], t)
	}
	out := []ForecastLine{}
	for c, ts := range byCat {
		amounts := make([]float64, len(ts))
		for i, t := range ts {
			amounts[i] = t.Amount.Float()
		}
		sort.Float64s(amounts)
		p90 := amounts[int(float64(len(amounts)-1)*0.9)]
		months := map[string]money.Cents{}
		for _, t := range ts {
			if t.Amount >= plan.OneOff && t.Amount.Float() > p90 {
				continue
			}
			months[t.Date[:7]] += t.Amount
		}
		series := make([]money.Cents, 12)
		for i := range series {
			m := time.Date(now.Year(), now.Month()-time.Month(12-i), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
			series[i] = months[m]
		}
		if v := medianCents(series); v > 0 {
			out = append(out, ForecastLine{Name: c, Kind: "other", Amount: v, Source: "history: median of 12 months"})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Amount != out[j].Amount {
			return out[i].Amount > out[j].Amount
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// compareLines puts each spending line's plan (a month on average over the
// full months ahead) beside its last 12 complete months, so a plan the past
// says is unrealistic shows: dating planned at €250 against €319 spent.
func compareLines(f *Forecast, lines, past []plan.Line, otherTotal money.Cents, txs []ledger.Tx, covered func(*ledger.Tx) bool, now time.Time) []LineCompare {
	full := f.Months
	if len(full) > 1 {
		full = full[1:]
	}
	thisM := now.Format("2006-01")
	history := map[int64][]plan.MonthCell{}
	for _, l := range past {
		history[l.ID] = l.History
	}
	out := []LineCompare{}
	for j, l := range lines {
		if l.Kind != "spending" {
			continue
		}
		var p money.Cents
		for _, m := range full {
			p += m.Lines[j].Amount
		}
		p /= money.Cents(len(full))
		var h money.Cents
		for _, c := range history[l.ID] {
			h += c.Spent
		}
		h /= 12
		out = append(out, LineCompare{Name: l.Name, Plan: p, History: h, Diff: p - h})
	}
	// Everything no line covers, at its full average (the plan takes the
	// median month).
	from := time.Date(now.Year(), now.Month()-12, 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
	var h money.Cents
	for i := range txs {
		t := &txs[i]
		if t.Kind == "expense" && t.Date[:7] >= from && t.Date[:7] < thisM && !covered(t) {
			h += t.Amount
		}
	}
	if otherTotal > 0 || h > 0 {
		out = append(out, LineCompare{Name: "Not in a line", Plan: otherTotal, History: h / 12, Diff: otherTotal - h/12})
	}
	sort.SliceStable(out, func(i, j int) bool { return absC(out[i].Diff) > absC(out[j].Diff) })
	return out
}

func absC(c money.Cents) money.Cents {
	if c < 0 {
		return -c
	}
	return c
}

func addMonthsYM(m string, n int) string {
	t, err := time.Parse("2006-01", m)
	if err != nil {
		return m
	}
	return t.AddDate(0, n, 0).Format("2006-01")
}

// fundUsual: each fund line's usual unplanned spending a month — the median
// of the last 12 complete months of what it paid, leaving out trip
// spending (trip:* tags), payments matched to a planned one-off and what a
// fixed line claims; at most the line's own amount.
//
// Also returns what each fund paid so far this month of that same kind.
func fundUsual(lines []plan.Line, txs []ledger.Tx, now time.Time) (usual, spentNow map[int64]money.Cents) {
	thisM := now.Format("2006-01")
	from := time.Date(now.Year(), now.Month()-12, 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
	matched := map[int64]bool{}
	var fixed []plan.Budget
	for _, l := range lines {
		if l.Kind == "fixed" {
			fixed = append(fixed, l.Budget)
		}
		for _, p := range l.PlannedItems {
			for _, id := range p.MatchedTxIDs {
				matched[id] = true
			}
		}
	}
	out, now0 := map[int64]money.Cents{}, map[int64]money.Cents{}
	for _, l := range lines {
		// Every fund, one that starts later too: from its start it spends
		// this usual month.
		if l.Kind != "spending" || !l.Fund {
			continue
		}
		months := map[string]money.Cents{}
		for i := range txs {
			t := &txs[i]
			m := t.Date[:7]
			if t.Kind != "expense" || m < from || m > thisM || matched[t.ID] || tripTagged(t.Tags) || !l.Matches(t) {
				continue
			}
			claimed := false
			for _, f := range fixed {
				claimed = claimed || f.Matches(t)
			}
			if claimed {
				continue
			}
			if m == thisM {
				now0[l.ID] += t.Amount
			} else {
				months[m] += t.Amount
			}
		}
		series := make([]money.Cents, 12)
		for i := range series {
			series[i] = months[time.Date(now.Year(), now.Month()-time.Month(12-i), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")]
		}
		out[l.ID] = medianCents(series) // capped per month by the line's amount then
	}
	return out, now0
}

func hasTag(tags []string, tag string) bool {
	for _, t := range tags {
		if t == tag {
			return true
		}
	}
	return false
}

func tripTagged(tags []string) bool {
	for _, t := range tags {
		if strings.HasPrefix(t, "trip:") {
			return true
		}
	}
	return false
}
