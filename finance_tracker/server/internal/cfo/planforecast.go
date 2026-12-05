package cfo

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"ft/internal/goals"
	"ft/internal/insights"
	"ft/internal/ledger"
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
	lineIDs := map[int64]bool{}
	for _, b := range active {
		lineIDs[b.ID] = b.Kind == "spending"
	}
	dated, _, unscheduled := datedItems(d, txs, now, horizonEnd, covered, datedOpts{taxMonth: 4, linked: lineIDs}, sc)
	f.Unscheduled = unscheduled
	// A goal paid from a line's fund: what the fund holds for it now is in
	// today's cash and goes in the goal's month (the line's later
	// additions are already spent month by month).
	if linked, err := goals.Linked(d, now); err == nil {
		skip := map[int64]bool{}
		if sc != nil {
			for _, id := range sc.SkipGoals {
				skip[id] = true
			}
		}
		for _, g := range linked {
			if g.Status != "active" || g.Fund.Held <= 0 || skip[g.ID] || !lineIDs[g.Fund.LineID] || g.TargetDate == "" || g.TargetDate > horizonEnd {
				continue
			}
			m := max(g.TargetDate[:7], thisM)
			dated[m] = append(dated[m], ForecastItem{ID: g.ID, Label: g.Name + " (from the " + g.Fund.Line + " fund)", Kind: "fund", Amount: g.Fund.Held})
		}
	}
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
	// What each fund's planned one-offs come to over the year ahead.
	fundAhead := map[int64]money.Cents{}
	yearEnd := addMonthsYM(thisM, 11)
	for _, l := range cur.Lines {
		for _, p := range l.PlannedItems {
			// Paid ones this year count too, so confirming a match doesn't
			// move the fund's regular spending.
			if m := p.Month(); m >= thisM && m <= yearEnd && l.FundIn(m) {
				fundAhead[l.ID] += p.Counted()
			}
		}
	}
	usage := map[int64]float64{}
	for _, l := range cur.Lines {
		usage[l.ID] = usageMax
		if l.Kind == "spending" && !l.FundIn(thisM) && !o.NoUsage {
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
					// A fund pays its planned one-offs on their dates; the rest
					// of its amount is the line's regular spending, so the
					// year's total stays the line's and isn't counted twice.
					if ahead := fundAhead[b.ID]; ahead > 0 {
						amt = max(0, amt-ahead/12)
						src += fmt.Sprintf(" less %s a month of planned one-offs", eurN(ahead/12))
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
