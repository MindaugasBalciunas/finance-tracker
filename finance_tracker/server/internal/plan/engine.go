package plan

import (
	"fmt"
	"math"
	"sort"
	"time"

	"ft/internal/ledger"
	"ft/internal/money"
)

// The budget engine turns budget lines + transactions into "how am I doing".
// Every consumer — the Plan page, the Home pulse, the AI tools — reads this
// one report, so a fund or a yearly line means the same thing everywhere.
//
//   - monthly line: this month's limit, this month's spend, limit − spend
//   - yearly line:  the annual amount, spend since 1 January, what's left
//   - fund:         available before this month's spending (carry-over +
//                   this month's share), this month's spend, available now
//
// Spending lines measure choices: rows claimed by a fixed line (alimony,
// mortgage) never count against a spending envelope.

type MonthCell struct {
	Month   string       `json:"month"`
	Budget  money.Cents  `json:"budget"`
	Spent   money.Cents  `json:"spent"`
	FundEnd *money.Cents `json:"fund_end,omitempty"`
}

type YearProgress struct {
	Year      int         `json:"year"`
	Budget    money.Cents `json:"budget"`
	Spent     money.Cents `json:"spent"`
	Pace      money.Cents `json:"pace"`
	Projected money.Cents `json:"projected"`
	Elapsed   float64     `json:"elapsed"`
}

type FundState struct {
	StartMonth   string      `json:"start_month"`
	Opening      money.Cents `json:"opening"`
	Contribution money.Cents `json:"contribution"`
	Spent        money.Cents `json:"spent"`
	Available    money.Cents `json:"available"`
	Contributed  money.Cents `json:"contributed"`
	Drawn        money.Cents `json:"drawn"`
}

type Suggestion struct {
	Amount money.Cents `json:"amount"`
	Median money.Cents `json:"median"`
	P75    money.Cents `json:"p75"`
	Mean   money.Cents `json:"mean"`
	Max    money.Cents `json:"max"`
	Months int         `json:"months"`
	Lumpy  bool        `json:"lumpy"`
	Basis  string      `json:"basis"`
}

type Line struct {
	Budget
	MonthlyShare money.Cents   `json:"monthly_share"`
	Budgeted     money.Cents   `json:"budgeted"`
	Spent        money.Cents   `json:"spent"`
	Remaining    money.Cents   `json:"remaining"`
	MonthSpent   money.Cents   `json:"month_spent"`
	Year         *YearProgress `json:"year,omitempty"`
	FundState    *FundState    `json:"fund_state,omitempty"`
	History      []MonthCell   `json:"history"`
	Suggestion   *Suggestion   `json:"suggestion,omitempty"`
	// Planned: the month's planned one-offs on the line (already in
	// Budgeted for a monthly line; spent from the fund for a fund).
	Planned []PlannedItem `json:"planned,omitempty"`
	// FundNeed: a fund's planned one-offs ahead and what it must add a
	// month to hold them by the last one's date.
	FundNeed *FundNeed `json:"fund_need,omitempty"`
	// AmountSource says where the month's amount comes from when it isn't
	// the plain step: "this month only" or "season × 2.02".
	AmountSource string `json:"amount_source,omitempty"`
}

type FundNeed struct {
	Upcoming money.Cents `json:"upcoming"` // planned one-offs from this month on (12 months)
	By       string      `json:"by"`       // the last one's month
	PerMonth money.Cents `json:"per_month"`
	Short    bool        `json:"short"` // the line adds less than that
}

type Unbudgeted struct {
	Category   string      `json:"category"`
	Spent      money.Cents `json:"spent"`
	YearSpent  money.Cents `json:"year_spent"`
	History    []MonthCell `json:"history"`
	Suggestion *Suggestion `json:"suggestion,omitempty"`
}

type Report struct {
	Month            string      `json:"month"`
	Months           []string    `json:"months"`
	IncomeBase       money.Cents `json:"income_base"`
	IncomeBaseSource string      `json:"income_base_source"`
	IncomeActual     money.Cents `json:"income_actual"`
	// IncomePlanned is the plan's own monthly income (the setting), before a
	// finished month or this month's short pay replaces IncomeBase: what a
	// usual month has, for judging whether the plan itself fits.
	IncomePlanned money.Cents `json:"income_planned"`
	// SalaryNote: this month's pay schedule changed (see SalaryChangeNote),
	// so its income reads unlike other months'. "" = nothing to say.
	SalaryNote string `json:"salary_note,omitempty"`
	// Refunds: money back this month; it reduces discretionary spending
	// (and so adds to safe to spend), never the income.
	Refunds         money.Cents `json:"refunds"`
	Lines           []Line      `json:"lines"`
	FixedPlanned    money.Cents `json:"fixed_planned"`
	SavingPlanned   money.Cents `json:"saving_planned"`
	SpendingPlanned money.Cents `json:"spending_planned"`
	FixedSpent      money.Cents `json:"fixed_spent"`
	// FixedExpense: the fixed lines' expenses only — without the mortgage
	// principal a loan line also matches, which SavedActual already holds —
	// so income = FixedExpense + SavedActual + DiscretionarySpent + left over.
	FixedExpense       money.Cents `json:"fixed_expense"`
	SavedActual        money.Cents `json:"saved_actual"`
	DiscretionarySpent money.Cents `json:"discretionary_spent"`
	FundContributions  money.Cents `json:"fund_contributions"`
	FundSpent          money.Cents `json:"fund_spent"`
	// FundOverdrawn: what funds paid this month beyond what they held
	// (opening + this month's share) — nothing was set aside for it, so it
	// comes out of this month's free money.
	FundOverdrawn money.Cents `json:"fund_overdrawn"`
	// Unreviewed: this month's spending still waiting in the bank inbox,
	// counted provisionally in discretionary spending and safe to spend
	// (filled in by cfo.BudgetReport, which can read the inbox).
	Unreviewed      money.Cents `json:"unreviewed,omitempty"`
	UnreviewedCount int         `json:"unreviewed_count,omitempty"`
	SafeToSpend     money.Cents `json:"safe_to_spend"`
	// OverIncome: how much the month's plan (fixed + saving + spending,
	// fund set-asides and planned one-offs included) exceeds the income
	// base, and OverItems the set-asides and one-offs that weigh most in
	// it. December 2026's plan came to €6,698.91 against €6,050 pay; the
	// app showed only a negative "left to spend", not why.
	OverIncome money.Cents `json:"over_income,omitempty"`
	OverItems  []OverItem  `json:"over_items,omitempty"`
	// LinesLeft: what the spending lines that aren't funds show left, as
	// Plan shows each (a monthly line's budget less its spend, a yearly
	// line's year less the year so far). Beside SafeToSpend it says how much
	// of the lines the month can't pay for: on 15 Dec 2026 the lines showed
	// €739.78 left and €237.84 was free, because the plan was €408.91 over
	// the pay and the Gifts fund €93.03 over what it held.
	LinesLeft money.Cents `json:"lines_left"`
	// Unlined: this month's free spending that no spending line counts
	// (a category without a line), net of refunds, which no line takes
	// back. Beside LinesLeft it names the money the lines don't see; a
	// yearly line's year-left is not part of it.
	Unlined money.Cents `json:"unlined"`
	// Free spending per month (discretionary minus what funds covered) —
	// the same money SafeToSpend draws on. For daily pace and "typical".
	FreeSpentByMonth map[string]money.Cents `json:"-"`
	// The same free spending by day of month ("2026-10" → day → amount), for
	// the month timeline and the typical-month curve.
	FreeSpentByDay map[string]map[int]money.Cents `json:"-"`
	// The same without one-offs (single payments of OneOff or more), for what
	// a typical month looks like: a big family dinner shouldn't set the pace.
	EverydayByDay map[string]map[int]money.Cents `json:"-"`
	Unbudgeted    []Unbudgeted                   `json:"unbudgeted"`
	// Free is the month's spending lines as needs and wants (see Free);
	// filled in by cfo.BudgetReports, which can read the category flags.
	Free *FreeBudget `json:"free,omitempty"`
	// FreeMoney is the month from the salary's side: free money, what was
	// spent of it (essential or optional), what is kept in funds and what is
	// left to spend (see FreeMoneyOf); filled in by cfo.BudgetReports.
	FreeMoney *FreeMoney `json:"free_money,omitempty"`
	// SpentByCategory: the month's free spending (expenses no fixed line
	// claims) by the transaction's own category, before refunds — for the
	// essential/optional split.
	SpentByCategory map[string]money.Cents `json:"-"`
	// SpentMust / SpentOptional: the part of the month's free spending the
	// owner marked a must or optional payment by payment (ledger.Tx.Need).
	// It is not in SpentByCategory: the mark wins over the category.
	SpentMust     money.Cents `json:"-"`
	SpentOptional money.Cents `json:"-"`
}

// OneOff is the size from which a single payment counts as a one-off rather
// than everyday spending (the cash planner uses the same line).
const OneOff = money.Cents(250 * 100)

func ym(date string) string { return date[:7] }

type dayAmount struct {
	day    int
	amount money.Cents
}

func dayOf(date string) int {
	d := 0
	for _, c := range date[8:10] {
		d = d*10 + int(c-'0')
	}
	return d
}

func addMonths(m string, n int) string {
	t, _ := time.Parse("2006-01", m)
	return t.AddDate(0, n, 0).Format("2006-01")
}

func quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	pos := q * float64(len(sorted)-1)
	lo, hi := int(math.Floor(pos)), int(math.Ceil(pos))
	return sorted[lo] + (sorted[hi]-sorted[lo])*(pos-float64(lo))
}

func ceilTo(v, step float64) float64 { return math.Ceil(v/step) * step }

// suggestFrom sizes an amount from a monthly spend series (euros). A steady
// line gets its 75th percentile; a lumpy one its mean, as a fund.
func suggestFrom(series []float64, period string, fund bool) *Suggestion {
	if len(series) < 3 {
		return nil
	}
	sorted := append([]float64(nil), series...)
	sort.Float64s(sorted)
	var sum float64
	zero := 0
	for _, v := range series {
		sum += v
		if v < 0.5 {
			zero++
		}
	}
	if sum < 1 {
		return nil
	}
	med, p75, mean := quantile(sorted, 0.5), quantile(sorted, 0.75), sum/float64(len(series))
	s := &Suggestion{Median: money.FromFloat(med), P75: money.FromFloat(p75), Mean: money.FromFloat(mean),
		Max: money.FromFloat(sorted[len(sorted)-1]), Months: len(series)}
	s.Lumpy = (zero >= len(series)/3 || mean > 1.5*math.Max(med, 1)) && mean >= 50
	var amt float64
	switch {
	case period == "yearly":
		amt = ceilTo(sum*12/float64(len(series)), 50)
		s.Basis = "last 12 months' total"
	case fund || s.Lumpy:
		amt = ceilTo(mean, 10)
		s.Basis = "monthly average — spend comes in bursts, so a fund carries it"
	default:
		amt = ceilTo(p75, 10)
		s.Basis = "75th-percentile month — 3 months in 4 fit"
	}
	if amt < 10 {
		return nil
	}
	s.Amount = money.FromFloat(amt)
	return s
}

// Compute evaluates every line for month (YYYY-MM).
func Compute(budgets []Budget, txs []ledger.Tx, month string, now time.Time, settings Settings) *Report {
	var lines []Budget
	var fixed []Budget
	for _, b := range budgets {
		if b.Archived {
			continue
		}
		lines = append(lines, b)
		if b.Kind == "fixed" {
			fixed = append(fixed, b)
		}
	}
	r := &Report{Month: month, Lines: []Line{}, Unbudgeted: []Unbudgeted{}}
	for i := 11; i >= 0; i-- {
		r.Months = append(r.Months, addMonths(month, -i))
	}
	sel, _ := time.Parse("2006-01", month)
	year := sel.Year()
	nowYM := now.Format("2006-01")

	spent := make([]map[string]money.Cents, len(lines))
	for i := range spent {
		spent[i] = map[string]money.Cents{}
	}
	discretionary := map[string]money.Cents{}
	spentCat := map[string]money.Cents{}
	freeByDay := map[string]map[int]money.Cents{}
	everydayByDay := map[string]map[int]money.Cents{}
	fundSpent := map[string]money.Cents{}
	fundDays := make([][]dayAmount, len(lines)) // this month's fund payments, per line
	fixedSpent := map[string]money.Cents{}
	fixedExpense := map[string]money.Cents{}
	saved := map[string]money.Cents{}
	income := map[string]money.Cents{}
	salaryIn := map[string]money.Cents{} // salary, in the month it pays for
	refunds := map[string]money.Cents{}
	unbudgeted := map[string]map[string]money.Cents{}
	firstYM := ""
	salary := settings.Salary()
	for i := range txs {
		t := &txs[i]
		m := ym(t.Date)
		if t.Kind == "income" { // salary counts in the month it pays for
			m = ym(FlowDate(t, salary))
		}
		if m > month {
			continue
		}
		if firstYM == "" || m < firstYM {
			firstYM = m
		}
		if t.Kind == "income" && ledger.Top(t.Category) == "refunds" {
			// Money back reduces spending, as in cash flow — not income.
			m = ym(t.Date)
			refunds[m] += t.Amount
			discretionary[m] -= t.Amount
			if freeByDay[m] == nil {
				freeByDay[m] = map[int]money.Cents{}
			}
			freeByDay[m][dayOf(t.Date)] -= t.Amount
			continue
		}
		if t.Kind == "income" {
			income[m] += t.Amount
			if ledger.Top(t.Category) == "salary" {
				salaryIn[m] += t.Amount
			}
			continue
		}
		// Money back out of a pension or broker counts against saving.
		dir := money.Cents(t.WealthDirection())
		saved[m] += dir * t.Amount
		isFixed := false
		for _, b := range fixed {
			if b.Matches(t) {
				isFixed = true
				break
			}
		}
		if isFixed {
			fixedSpent[m] += t.Amount
			if t.Kind == "expense" {
				fixedExpense[m] += t.Amount
			}
		}
		disc := t.Kind == "expense" && !isFixed
		if disc {
			discretionary[m] += t.Amount
			if m == month {
				switch t.Need {
				case "must":
					r.SpentMust += t.Amount
				case "optional":
					r.SpentOptional += t.Amount
				default:
					spentCat[t.Category] += t.Amount
				}
			}
		}
		covered, fundTx := false, false
		for j, b := range lines {
			if !b.Matches(t) {
				continue
			}
			if b.Kind == "spending" {
				if !disc {
					continue
				}
				covered = true
				if b.FundIn(m) {
					fundTx = true
					if m == month {
						fundDays[j] = append(fundDays[j], dayAmount{dayOf(t.Date), t.Amount})
					}
				}
			}
			if b.Kind == "saving" && t.Category != "transfer.internal" {
				spent[j][m] += dir * t.Amount
				continue
			}
			spent[j][m] += t.Amount
		}
		if fundTx {
			fundSpent[m] += t.Amount
		}
		if disc && !fundTx {
			if freeByDay[m] == nil {
				freeByDay[m] = map[int]money.Cents{}
			}
			freeByDay[m][dayOf(t.Date)] += t.Amount
			if t.Amount < OneOff {
				if everydayByDay[m] == nil {
					everydayByDay[m] = map[int]money.Cents{}
				}
				everydayByDay[m][dayOf(t.Date)] += t.Amount
			}
		}
		if disc && !covered {
			c := ledger.Top(t.Category)
			if unbudgeted[c] == nil {
				unbudgeted[c] = map[string]money.Cents{}
			}
			unbudgeted[c][m] += t.Amount
		}
	}

	lastComplete := addMonths(month, -1)
	if month >= nowYM {
		lastComplete = addMonths(nowYM, -1)
	}
	var suggestMonths []string
	for i := 11; i >= 0; i-- {
		m := addMonths(lastComplete, -i)
		if firstYM != "" && m >= firstYM {
			suggestMonths = append(suggestMonths, m)
		}
	}
	elapsed := float64(sel.Month()) / 12
	if month == nowYM {
		days := float64(time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day())
		elapsed = (float64(now.Month()-1) + float64(now.Day())/days) / 12
	}

	for i, b := range lines {
		// A monthly line's limit is its seasonal amount plus the month's
		// planned one-offs; a fund puts its flat base aside every month (the
		// season and the one-offs are spent from it).
		amount := b.AmountFor(month)
		limit := amount
		if b.FundIn(month) {
			amount = b.BaseFor(month)
			limit = amount
		} else {
			limit = b.LimitFor(month)
		}
		share := b.MonthlyShare(limit)
		sp := spent[i]
		l := Line{Budget: b, MonthlyShare: share, MonthSpent: sp[month], Planned: ItemsIn(b.PlannedItems, b.ID, month)}
		switch {
		case b.Overridden(month):
			l.AmountSource = "this month only"
		case b.Weight(month) != 1:
			l.AmountSource = fmt.Sprintf("season × %.2f", b.Weight(month))
			if b.FundIn(month) {
				l.AmountSource += " (spending; the fund adds its base)"
			}
		}
		// Amount is the line's base for the month — what the editor changes;
		// Budgeted is what the month gets (season, override, one-offs).
		l.Amount = b.BaseFor(month)
		var fundEnd map[string]money.Cents
		switch {
		case b.FundIn(month):
			start := b.StartMonth
			if start == "" {
				start = month
			}
			fs := &FundState{StartMonth: start}
			fundEnd = map[string]money.Cents{}
			var bal money.Cents
			for m := start; m <= month; m = addMonths(m, 1) {
				c := b.MonthlyShare(b.BaseFor(m))
				if m == month {
					fs.Opening, fs.Contribution, fs.Spent = bal, c, sp[m]
				}
				bal += c - sp[m]
				fs.Contributed += c
				fs.Drawn += sp[m]
				fundEnd[m] = bal
			}
			fs.Available = bal
			l.FundState = fs
			l.FundNeed = fundNeed(b, month, bal, fs.Spent)
			l.Budgeted = fs.Opening + fs.Contribution
			l.Spent = fs.Spent
			l.Remaining = fs.Available
			r.FundContributions += fs.Contribution
			if over := fs.Spent - max(fs.Opening, 0) - fs.Contribution; over > 0 {
				r.FundOverdrawn += over
				// The day-by-day free spending shows the overdraft on the day
				// a payment went past what the fund held.
				days := fundDays[i]
				sort.SliceStable(days, func(a, c int) bool { return days[a].day < days[c].day })
				held, paid := max(fs.Opening, 0)+fs.Contribution, money.Cents(0)
				for _, d := range days {
					before := paid
					paid += d.amount
					if beyond := paid - max(held, before); beyond > 0 {
						if freeByDay[month] == nil {
							freeByDay[month] = map[int]money.Cents{}
						}
						freeByDay[month][d.day] += beyond
					}
				}
			}
		case b.Period == "yearly":
			amount = limit
			yp := &YearProgress{Year: year, Budget: amount, Elapsed: elapsed}
			for m := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC); m.Format("2006-01") <= month; m = m.AddDate(0, 1, 0) {
				yp.Spent += sp[m.Format("2006-01")]
			}
			yp.Pace = money.FromFloat(amount.Float() * elapsed)
			if elapsed > 0 {
				yp.Projected = money.FromFloat(yp.Spent.Float() / elapsed)
			}
			l.Year = yp
			l.Budgeted, l.Spent, l.Remaining = amount, yp.Spent, amount-yp.Spent
		default:
			l.Budgeted, l.Spent, l.Remaining = limit, sp[month], limit-sp[month]
		}
		for _, m := range r.Months {
			cell := MonthCell{Month: m, Budget: b.MonthlyShare(b.BaseFor(m)), Spent: sp[m]}
			if !b.FundIn(m) {
				cell.Budget = b.MonthlyShare(b.LimitFor(m))
			}
			if v, ok := fundEnd[m]; ok {
				v := v
				cell.FundEnd = &v
			}
			l.History = append(l.History, cell)
		}
		if b.Kind == "spending" {
			var series []float64
			for _, m := range suggestMonths {
				series = append(series, sp[m].Float())
			}
			// A seasonal line's months differ by design: one flat suggestion
			// would undo the profile, so the season suggestion stands instead.
			if s := suggestFrom(series, b.Period, b.Fund); s != nil && b.Season == nil {
				base := b.BaseFor(month)
				if base <= 0 || math.Abs(s.Amount.Float()-base.Float())/base.Float() > 0.15 || (s.Lumpy && !b.Fund && b.Period == "monthly") {
					l.Suggestion = s
				}
			}
		}
		switch b.Kind {
		case "fixed":
			r.FixedPlanned += share
		case "saving":
			r.SavingPlanned += share
		case "spending":
			r.SpendingPlanned += share
		}
		r.Lines = append(r.Lines, l)
	}
	r.DiscretionarySpent = discretionary[month]
	r.SpentByCategory = spentCat
	r.FundSpent = fundSpent[month]
	r.FreeSpentByDay = freeByDay
	r.EverydayByDay = everydayByDay
	r.FreeSpentByMonth = map[string]money.Cents{}
	for m, v := range discretionary {
		r.FreeSpentByMonth[m] = v - fundSpent[m]
	}
	r.FixedSpent, r.FixedExpense = fixedSpent[month], fixedExpense[month]
	r.SavedActual = saved[month]
	r.IncomeActual = income[month]
	r.Refunds = refunds[month]

	cats := make([]string, 0, len(unbudgeted))
	for c := range unbudgeted {
		cats = append(cats, c)
	}
	sort.Strings(cats)
	for _, c := range cats {
		byM := unbudgeted[c]
		u := Unbudgeted{Category: c, Spent: byM[month]}
		for m := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC); m.Format("2006-01") <= month; m = m.AddDate(0, 1, 0) {
			u.YearSpent += byM[m.Format("2006-01")]
		}
		var recent money.Cents
		for _, m := range r.Months {
			u.History = append(u.History, MonthCell{Month: m, Spent: byM[m]})
			recent += byM[m]
		}
		if u.Spent == 0 && recent == 0 {
			continue
		}
		var series []float64
		for _, m := range suggestMonths {
			series = append(series, byM[m].Float())
		}
		u.Suggestion = suggestFrom(series, "monthly", false)
		r.Unbudgeted = append(r.Unbudgeted, u)
	}
	sort.SliceStable(r.Unbudgeted, func(i, j int) bool {
		if r.Unbudgeted[i].Spent != r.Unbudgeted[j].Spent {
			return r.Unbudgeted[i].Spent > r.Unbudgeted[j].Spent
		}
		return r.Unbudgeted[i].YearSpent > r.Unbudgeted[j].YearSpent
	})

	r.IncomeBase, r.IncomeBaseSource = IncomeBase(settings, income, month, nowYM)
	r.IncomePlanned = r.IncomeBase
	// A finished month whose pay window has closed (a salary paid by the rule's
	// day of the next month counts for it) is measured against what actually
	// came in, so a new salary setting never rewrites the past. Gross mode
	// models salary, so it takes the salary that arrived; a fixed amount
	// models all income. Until the window closes — and for this month and the
	// ones ahead — the setting stands in.
	if SalarySettled(month, salary, now) {
		switch {
		case settings.IncomeMode == "gross" && salaryIn[month] > 0:
			r.IncomeBase, r.IncomeBaseSource = salaryIn[month], "salary received for that month"
		case settings.IncomeMode == "manual" && income[month] > 0:
			r.IncomeBase, r.IncomeBaseSource = income[month], "income received that month"
		}
	}
	// This month, when pay counts in the month it arrives and the month's pay
	// is already in (at least half the plan, as ExpectSalary reads it): no
	// more is coming, so the month is measured against what came. Otherwise a
	// short pay — the first, partial one after a job change — left €6,050
	// "to spend" when €4,125 had arrived, and left to spend overstated the
	// month by the difference.
	if month == nowYM && settings.IncomeMode == "gross" && PayInMonth(month, salary) && salaryIn[month]*2 >= r.IncomeBase && salaryIn[month] != r.IncomeBase {
		r.IncomeBase, r.IncomeBaseSource = salaryIn[month], "salary received this month"
	}
	r.SalaryNote = SalaryChangeNote(month, salary)
	r.SafeToSpend = r.IncomeBase - r.FixedPlanned - r.SavingPlanned - r.FundContributions - (r.DiscretionarySpent - r.FundSpent) - r.FundOverdrawn
	r.OverIncome, r.OverItems = overIncome(r, month)
	r.Unlined = r.DiscretionarySpent - r.FundSpent
	for _, l := range r.Lines {
		if l.Kind == "spending" && l.FundState == nil {
			r.LinesLeft += l.Remaining
			r.Unlined -= l.MonthSpent
		}
	}
	return r
}

// OverItem is one thing that takes a month's plan past its income.
type OverItem struct {
	Name   string      `json:"name"`
	Line   string      `json:"line"`
	Kind   string      `json:"kind"` // fund (a set-aside) | planned (a one-off)
	Amount money.Cents `json:"amount"`
}

// overIncome: by how much the plan exceeds the income base, and the
// discretionary pieces behind it, largest first — the funds' set-asides and
// the month's planned one-offs on ordinary lines. Fixed and saving lines
// aren't listed: they are what the month is built around.
func overIncome(r *Report, month string) (money.Cents, []OverItem) {
	over := r.FixedPlanned + r.SavingPlanned + r.SpendingPlanned - r.IncomeBase
	if over <= 0 || r.IncomeBase <= 0 {
		return 0, nil
	}
	var items []OverItem
	for _, l := range r.Lines {
		if l.Kind != "spending" {
			continue
		}
		if l.FundIn(month) {
			if l.MonthlyShare > 0 {
				items = append(items, OverItem{Name: l.Name, Line: l.Name, Kind: "fund", Amount: l.MonthlyShare})
			}
			continue
		}
		for _, p := range l.Planned {
			if p.Status != "skipped" && p.Amount > 0 {
				items = append(items, OverItem{Name: p.Label, Line: l.Name, Kind: "planned", Amount: p.Amount})
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Amount > items[j].Amount })
	return over, items[:min(5, len(items))]
}

// fundNeed: what a fund must add a month, from next month to the last
// planned one-off within a year, to hold them all by then — Novaturas'
// €1,526 in January out of a Travel fund holding €1,050 needs €476 more.
//
// This month's own planned one-offs may be paid already but not yet
// confirmed: the fund is then judged before this month's spending, so the
// payment isn't counted once as spent and again as still to come.
func fundNeed(b Budget, month string, available, spentThisMonth money.Cents) *FundNeed {
	end := addMonths(month, 12)
	var n FundNeed
	thisMonth := false
	for _, p := range b.PlannedItems {
		m := p.Month()
		if p.Status != "planned" || m < month || m > end {
			continue
		}
		n.Upcoming += p.Amount
		thisMonth = thisMonth || m == month
		if m > n.By {
			n.By = m
		}
	}
	if n.Upcoming == 0 {
		return nil
	}
	months := 0
	for m := addMonths(month, 1); m <= n.By; m = addMonths(m, 1) {
		months++
	}
	if thisMonth {
		available += max(0, spentThisMonth)
	}
	short := n.Upcoming - max(0, available)
	if short > 0 {
		if months == 0 {
			n.PerMonth = short
		} else {
			n.PerMonth = (short + money.Cents(months) - 1) / money.Cents(months)
		}
	}
	n.Short = n.PerMonth > b.MonthlyShare(b.BaseFor(addMonths(month, 1))) || (months == 0 && n.PerMonth > 0)
	return &n
}

// IncomeBase is the monthly income the plan measures against.
func IncomeBase(s Settings, income map[string]money.Cents, month, nowYM string) (money.Cents, string) {
	switch s.IncomeMode {
	case "manual":
		if s.ManualIncome > 0 {
			return s.ManualIncome, "manual"
		}
	case "gross":
		if g := s.GrossFor(month); g > 0 {
			return LTNetSalary(g, s.MonthlyDeductions), "gross salary, net of LT taxes"
		}
	}
	last := addMonths(month, -1)
	if month > nowYM {
		last = addMonths(nowYM, -1)
	}
	var v []float64
	for i := 0; i < 12; i++ {
		if x := income[addMonths(last, -i)]; x > 0 {
			v = append(v, x.Float())
		}
	}
	return money.FromFloat(median(v)), "median of the last 12 complete months"
}
