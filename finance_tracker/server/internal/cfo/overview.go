// Package cfo assembles the cross-domain views — the Home overview, the
// plan report and the monthly briefing — from ledger, wealth, plan and
// insights. The API and the AI assistant both read these, so a number on
// the Home screen and in a chat answer is the same number.
package cfo

import (
	"database/sql"
	"math"
	"sort"
	"strings"
	"time"

	"ft/internal/insights"
	"ft/internal/ledger"
	"ft/internal/money"
	"ft/internal/plan"
	"ft/internal/wealth"
)

type Change struct {
	Value money.Cents `json:"value"`
	Delta money.Cents `json:"delta"`
}

type Overview struct {
	Cash        *CashPlan              `json:"cash,omitempty"` // per-account cash until the next payday
	Actions     []Action               `json:"actions"`        // "needs you": one list of things to do, most urgent first
	Date        string                 `json:"date"`
	NetWorth    money.Cents            `json:"net_worth"`
	Liquid      money.Cents            `json:"liquid"`
	Debt        money.Cents            `json:"debt"`
	ByGroup     map[string]money.Cents `json:"by_group"`
	NetWorth30d money.Cents            `json:"net_worth_30d"` // change vs 30 days ago
	NetWorthYTD money.Cents            `json:"net_worth_ytd"` // change since 31 Dec
	NetWorth12m money.Cents            `json:"net_worth_12m"` // change vs a year ago
	Liquid30d   money.Cents            `json:"liquid_30d"`
	LiquidYTD   money.Cents            `json:"liquid_ytd"`
	Liquid12m   money.Cents            `json:"liquid_12m"`
	Spark       []SparkPoint           `json:"spark"` // 24 month-ends
	Month       insights.Flow          `json:"month"` // this month so far
	LastMonth   insights.Flow          `json:"last_month"`
	Avg12       insights.Flow          `json:"avg12"` // trailing 12 complete months, monthly average
	// A usual month over the same twelve: the median, which a bonus month
	// can't lift the way it lifts the average.
	UsualSaved    money.Cents        `json:"usual_saved"`
	UsualRate     float64            `json:"usual_rate"`
	Year          insights.Flow      `json:"year"`           // year to date
	MonthProgress float64            `json:"month_progress"` // share of the month elapsed
	Plan          PlanPulse          `json:"plan"`
	Emergency     insights.Emergency `json:"emergency"`
	// The emergency fund after what leaves before payday and the wish
	// list's set-asides: what the plan and the payday checklist go by.
	EmergencyPlan *EmergencyPlan       `json:"emergency_plan,omitempty"`
	FIProgress    float64              `json:"fi_progress"`
	YearsToFI     float64              `json:"years_to_fi"`
	Anomalies     []insights.Anomaly   `json:"anomalies"`
	Upcoming      []insights.Recurring `json:"upcoming"` // recurring charges expected in the next 14 days
	Stale         map[string]string    `json:"stale"`
	InboxOpen     int                  `json:"inbox_open"`
	Checks        []Check              `json:"checks"`
	ReviewMonth   string               `json:"review_month,omitempty"` // first week: last month's review is ready
	// Close is last month's close, while it is still open (first ten days).
	Close  *MonthClose `json:"close,omitempty"`
	Recent []ledger.Tx `json:"recent"`
}

type SparkPoint struct {
	Date   string      `json:"date"`
	Value  money.Cents `json:"value"`
	Liquid money.Cents `json:"liquid"`
}

type PlanPulse struct {
	SafeToSpend money.Cents `json:"safe_to_spend"` // free money left this month
	IncomeBase  money.Cents `json:"income_base"`
	// Daily view of the same money.
	FreeSpent      money.Cents `json:"free_spent"`       // free spending so far this month
	DaysLeft       int         `json:"days_left"`        // including today
	PerDayLeft     money.Cents `json:"per_day_left"`     // safe to spend ÷ days left
	AvgDay         money.Cents `json:"avg_day"`          // this month's free spending per elapsed day
	TypicalOneOffs money.Cents `json:"typical_one_offs"` // one-offs (€250+) per month over the same months
	TypicalDay     money.Cents `json:"typical_day"`      // everyday spending per day (one-offs of €250+ left out), previous 6 complete months
	// The rest of the month as your typical month spends it: its everyday
	// rhythm after today plus a pro-rata share of its one-offs. Backtested
	// over twelve months this beat this-month's pace and typical-without-
	// one-offs: one-offs happen most months, so leaving them out promised
	// surpluses that never came.
	ExpectedRest  money.Cents `json:"expected_rest"`
	ExpectedDay   money.Cents `json:"expected_day"`          // expected rest ÷ days after today
	ProjectedLeft money.Cents `json:"projected_left"`        // safe to spend − expected rest
	RunOutDay     int         `json:"run_out_day,omitempty"` // first day the forecast passes the free money
	// The same projection with the month's fund set-asides left in: what the
	// month ends with if nothing goes into the funds. Projected left takes
	// the set-asides off first, so when it is negative this says whether the
	// spending itself overruns the income or only the set-asides can't all
	// happen — on 11 Dec −€1,102 left was +€188 before €1,290 of set-asides.
	ProjectedBeforeFunds money.Cents `json:"projected_left_before_funds"`
	FundsShortfall       money.Cents `json:"funds_shortfall"` // set-asides that won't happen this month at this pace (0 … fund set-aside)
	// FreePlanned is the month's free money as planned: income base −
	// fixed − saving − fund set-asides.
	FreePlanned money.Cents `json:"free_planned"`
	// Track is how recent complete months ended against this plan — the
	// test of whether the plan fits how the household really spends.
	Track []MonthEnd `json:"track"`
	// FundsOver names the funds that paid beyond what they held this month.
	FundsOver []LineBrief `json:"funds_over,omitempty"`
	// Unreviewed is spending still waiting in the bank inbox (booked rows,
	// or reservations flagged for a look). It is counted provisionally in
	// free spending and safe to spend, so the day you spend moves the day.
	Unreviewed      money.Cents `json:"unreviewed,omitempty"`
	UnreviewedCount int         `json:"unreviewed_count,omitempty"`
	// Free is this month's spending lines — the budget you choose how to
	// spend, obligations and saving left out — with needs and wants apart.
	Free plan.FreeBudget `json:"free"`
	// FreeMoney: the same month from the salary's side — free money, spent
	// (essential/optional), kept in funds, left to spend.
	FreeMoney *plan.FreeMoney `json:"free_money,omitempty"`
	Over      []LineBrief     `json:"over"`  // spending lines over budget
	Lines     []LineBrief     `json:"lines"` // busiest spending lines (most of budget used first)
	Spent     money.Cents     `json:"spent"`
	Budgeted  money.Cents     `json:"budgeted"`
	// How safe-to-spend is reached: income base − fixed − saving − fund
	// set-asides − free spending so far.
	IncomeActual  money.Cents `json:"income_actual"`
	FixedPlanned  money.Cents `json:"fixed_planned"`
	FixedSpent    money.Cents `json:"fixed_spent"`
	SavingPlanned money.Cents `json:"saving_planned"`
	SavedActual   money.Cents `json:"saved_actual"`
	FundSetAside  money.Cents `json:"fund_set_aside"`
	// OverIncome / OverItems: the month's plan beyond its income and what
	// weighs most in it (plan.Report's), so the overview says it too.
	OverIncome money.Cents     `json:"over_income,omitempty"`
	OverItems  []plan.OverItem `json:"over_items,omitempty"`
	// LinesLeft: what the non-fund spending lines show left (plan.Report's).
	LinesLeft money.Cents `json:"lines_left"`
	// Unlined: free spending no line counts, incl. rows not reviewed yet.
	Unlined money.Cents `json:"unlined"`
	// FundOverdrawn: funds paid beyond what they held — taken from free money.
	FundOverdrawn money.Cents  `json:"fund_overdrawn"`
	Fixed         []FixedBrief `json:"fixed"` // each obligation: paid, or when it is due
	// The month as a timeline: free spending day by day (cumulative), the
	// typical month's curve, and dated events (obligations, income).
	Days   []DayPoint   `json:"days"`
	Events []MonthEvent `json:"events"`
}

type DayPoint struct {
	Day     int          `json:"day"`
	Spent   money.Cents  `json:"spent"`          // free spending that day (0 after today)
	Cum     *money.Cents `json:"cum,omitempty"`  // cumulative, up to today only
	Typical money.Cents  `json:"typical"`        // average cumulative everyday spending (no one-offs) by this day, last 6 months
	Proj    *money.Cents `json:"proj,omitempty"` // forecast cumulative spending, from today on
}

// MonthEnd is a complete month measured against today's budget lines and,
// once its pay window has closed, the income that actually came in.
type MonthEnd struct {
	Month string      `json:"month"`
	Left  money.Cents `json:"left"`  // safe to spend at month end (negative = over)
	Spent money.Cents `json:"spent"` // free spending, incl. what funds paid beyond what they held
}

type MonthEvent struct {
	Day    int         `json:"day"`
	Kind   string      `json:"kind"` // fixed | income
	Label  string      `json:"label"`
	Amount money.Cents `json:"amount"`
	Done   bool        `json:"done"`
}

type FixedBrief struct {
	Name     string      `json:"name"`
	Budgeted money.Cents `json:"budgeted"`
	Spent    money.Cents `json:"spent"`
	Due      string      `json:"due,omitempty"`  // next expected payment this month, from recurring costs
	Paid     string      `json:"paid,omitempty"` // last payment this month
}

type LineBrief struct {
	Name      string      `json:"name"`
	Spent     money.Cents `json:"spent"`
	Budgeted  money.Cents `json:"budgeted"`
	Remaining money.Cents `json:"remaining"`
}

// BudgetReport runs the plan engine for a month.
func BudgetReport(d *sql.DB, month string, now time.Time) (*plan.Report, error) {
	rs, err := BudgetReports(d, []string{month}, now)
	if err != nil {
		return nil, err
	}
	return rs[month], nil
}

// BudgetReports runs the plan engine for several months over one read of
// the ledger. Home used to read every transaction 17 times — twice per
// month for its six-month track record and the month in progress.
func BudgetReports(d *sql.DB, months []string, now time.Time) (map[string]*plan.Report, error) {
	budgets, err := plan.List(d, false)
	if err != nil {
		return nil, err
	}
	settings := plan.LoadSettings(d)
	// A few days into the next month, so its early salary reaches this month.
	extra := plan.MaxSalaryDays(settings.Salary())
	type window struct{ from, to string }
	wins := map[string]window{}
	var lo, hi string
	for _, month := range months {
		sel, _ := time.Parse("2006-01", month)
		w := window{sel.AddDate(-1, 0, 0).Format("2006-01") + "-01", sel.AddDate(0, 1, extra-1).Format("2006-01-02")}
		// Funds need their whole history since their start month.
		for _, b := range budgets {
			if b.Fund && b.StartMonth != "" && b.StartMonth+"-01" < w.from {
				w.from = b.StartMonth + "-01"
			}
		}
		wins[month] = w
		if lo == "" || w.from < lo {
			lo = w.from
		}
		if w.to > hi {
			hi = w.to
		}
	}
	all, err := ledger.All(d, ledger.Filter{From: lo, To: hi})
	if err != nil {
		return nil, err
	}
	// The income base looks back 12 complete months from today.
	inc, err := ledger.All(d, ledger.Filter{From: now.AddDate(-1, -1, 0).Format("2006-01") + "-01", Kind: "income"})
	if err != nil {
		return nil, err
	}
	cats, err := ledger.CategoryMap(d)
	if err != nil {
		return nil, err
	}
	out := map[string]*plan.Report{}
	for _, month := range months {
		w := wins[month]
		// Each month sees exactly the rows its own read used to return.
		var txs []ledger.Tx
		seen := map[int64]bool{}
		for _, t := range all {
			if t.Date >= w.from && t.Date <= w.to {
				txs = append(txs, t)
				seen[t.ID] = true
			}
		}
		for _, t := range inc {
			if !seen[t.ID] {
				txs = append(txs, t)
			}
		}
		r := plan.Compute(budgets, txs, month, now, settings)
		// The month in progress counts bank rows not reviewed yet, so Home, Plan
		// and the assistants agree on one left-to-spend.
		if month == now.Format("2006-01") {
			r.Unreviewed, r.UnreviewedCount = countUnreviewed(d, r, month, now.Format("2006-01-02"))
			r.DiscretionarySpent += r.Unreviewed
		}
		free := plan.Free(r, cats)
		r.Free = &free
		fm := plan.FreeMoneyOf(r, cats)
		r.FreeMoney = &fm
		out[month] = r
	}
	return out, nil
}

// lastMonths is the n months before now's, oldest first.
func lastMonths(now time.Time, n int) []string {
	var out []string
	for i := n; i >= 1; i-- {
		out = append(out, time.Date(now.Year(), now.Month()-time.Month(i), 1, 0, 0, 0, 0, time.UTC).Format("2006-01"))
	}
	return out
}

// BuildOverview is the Home screen.
func BuildOverview(d *sql.DB, now time.Time, inboxOpen int) (*Overview, error) {
	return buildOverview(d, now, inboxOpen, nil)
}

// buildOverview also hands back this month's plan report through month
// (when not nil), so the payday checklist doesn't run the engine again.
func buildOverview(d *sql.DB, now time.Time, inboxOpen int, month **plan.Report) (*Overview, error) {
	book, err := wealth.LoadBook(d)
	if err != nil {
		return nil, err
	}
	today := now.Format("2006-01-02")
	snap := book.SnapshotAt(today, true)
	o := &Overview{Date: today, NetWorth: snap.NetWorth, Liquid: snap.Liquid, Debt: snap.Debt, ByGroup: snap.ByGroup, Stale: snap.Stale, InboxOpen: inboxOpen}
	ago30 := book.SnapshotAt(now.AddDate(0, 0, -30).Format("2006-01-02"), false)
	yearEnd := book.SnapshotAt(time.Date(now.Year()-1, 12, 31, 0, 0, 0, 0, time.UTC).Format("2006-01-02"), false)
	ago12 := book.SnapshotAt(now.AddDate(-1, 0, 0).Format("2006-01-02"), false)
	o.NetWorth30d, o.Liquid30d = snap.NetWorth-ago30.NetWorth, snap.Liquid-ago30.Liquid
	o.NetWorthYTD, o.LiquidYTD = snap.NetWorth-yearEnd.NetWorth, snap.Liquid-yearEnd.Liquid
	o.NetWorth12m, o.Liquid12m = snap.NetWorth-ago12.NetWorth, snap.Liquid-ago12.Liquid
	for _, h := range book.History(now.AddDate(-2, 0, 0).Format("2006-01-02"), today, "month") {
		o.Spark = append(o.Spark, SparkPoint{h.Date, h.NetWorth, h.Liquid})
	}

	txs, err := ledger.All(d, ledger.Filter{From: now.AddDate(-2, 0, 0).Format("2006-01") + "-01"})
	if err != nil {
		return nil, err
	}
	cats, _ := ledger.CategoryMap(d)
	flows := insights.CashFlow(txs, cats, "month", plan.LoadSettings(d).Salary())
	thisM := now.Format("2006-01")
	lastM := ledger.AddMonths(now, -1)
	var avg insights.Flow
	n := 0
	var savedM []money.Cents
	var rates []float64
	for _, f := range flows {
		switch {
		case f.Period == thisM:
			o.Month = f
		case f.Period == lastM:
			o.LastMonth = f
		}
		if f.Period < thisM && f.Period >= ledger.AddMonths(now, -12) {
			avg.Income += f.Income
			avg.Spending += f.Spending
			avg.Essential += f.Essential
			avg.Discretionary += f.Discretionary
			avg.Saved += f.Saved
			avg.Invested += f.Invested
			avg.Principal += f.Principal
			avg.Refunds += f.Refunds
			avg.PayrollPension += f.PayrollPension
			n++
			savedM = append(savedM, f.Saved)
			if f.Income > 0 {
				rates = append(rates, float64(f.Saved)/float64(f.Income))
			}
		}
		if f.Period[:4] == thisM[:4] {
			o.Year.Income += f.Income
			o.Year.Spending += f.Spending
			o.Year.Saved += f.Saved
			o.Year.Invested += f.Invested
			o.Year.Essential += f.Essential
			o.Year.Discretionary += f.Discretionary
			o.Year.Principal += f.Principal
			o.Year.Refunds += f.Refunds
			o.Year.PayrollPension += f.PayrollPension
		}
	}
	if n > 0 {
		div := money.Cents(n)
		avg.Income, avg.Spending, avg.Essential, avg.Discretionary = avg.Income/div, avg.Spending/div, avg.Essential/div, avg.Discretionary/div
		avg.Saved, avg.Invested, avg.Principal = avg.Saved/div, avg.Invested/div, avg.Principal/div
		avg.Refunds, avg.PayrollPension = avg.Refunds/div, avg.PayrollPension/div
		if avg.Income > 0 {
			avg.SavingsRate = float64(avg.Saved) / float64(avg.Income)
		}
	}
	avg.Period = "avg12"
	o.UsualSaved = medianCents(savedM)
	if len(rates) > 0 {
		sort.Float64s(rates)
		if k := len(rates); k%2 == 1 {
			o.UsualRate = rates[k/2]
		} else {
			o.UsualRate = (rates[k/2-1] + rates[k/2]) / 2
		}
	}
	o.Avg12 = avg
	o.Year.Period = thisM[:4]
	if o.Year.Income > 0 {
		o.Year.SavingsRate = float64(o.Year.Saved) / float64(o.Year.Income)
	}
	dim := time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	o.MonthProgress = float64(now.Day()) / float64(dim)

	var fixedCats [][]string
	track := lastMonths(now, 6)
	reports, rerr := BudgetReports(d, append(track, thisM), now)
	if month != nil {
		*month = reports[thisM]
	}
	o.Plan.Free = plan.Free(&plan.Report{}, nil) // empty lists, not null, if the engine fails
	if r := reports[thisM]; rerr == nil {
		o.Plan = PlanPulse{SafeToSpend: r.SafeToSpend, IncomeBase: r.IncomeBase, IncomeActual: r.IncomeActual,
			FixedPlanned: r.FixedPlanned, FixedSpent: r.FixedSpent, SavingPlanned: r.SavingPlanned, SavedActual: r.SavedActual, FundSetAside: r.FundContributions, FundOverdrawn: r.FundOverdrawn, OverIncome: r.OverIncome, OverItems: r.OverItems, LinesLeft: r.LinesLeft, Unlined: r.Unlined}
		o.Plan.Unreviewed, o.Plan.UnreviewedCount = r.Unreviewed, r.UnreviewedCount
		o.Plan.Unlined += r.Unreviewed // counted off safe to spend, on no line
		o.Plan.Free = *r.Free
		o.Plan.FreeMoney = r.FreeMoney
		// The plan's usual month (its income setting), not this month's: a
		// short first pay after a job change made "the plan leaves −€477".
		o.Plan.FreePlanned = r.IncomePlanned - r.FixedPlanned - r.SavingPlanned - r.FundContributions
		o.Plan.fillDaily(r.FreeSpentByMonth, r.EverydayByDay, now)
		o.Plan.fillTimeline(r.FreeSpentByDay, r.EverydayByDay, now)
		for _, l := range r.Lines {
			if fs := l.FundState; fs != nil {
				if held := max(fs.Opening, 0) + fs.Contribution; fs.Spent > held {
					o.Plan.FundsOver = append(o.Plan.FundsOver, LineBrief{l.Name, fs.Spent, held, held - fs.Spent})
				}
			}
			if l.Kind == "fixed" {
				o.Plan.Fixed = append(o.Plan.Fixed, FixedBrief{Name: l.Name, Budgeted: l.Budgeted, Spent: l.Spent})
				fixedCats = append(fixedCats, l.Categories)
			}
			if l.Kind != "spending" {
				continue
			}
			o.Plan.Spent += l.Spent
			o.Plan.Budgeted += l.Budgeted
			b := LineBrief{l.Name, l.Spent, l.Budgeted, l.Remaining}
			if l.Remaining < 0 {
				o.Plan.Over = append(o.Plan.Over, b)
			}
			if l.Budgeted > 0 {
				o.Plan.Lines = append(o.Plan.Lines, b)
			}
		}
		sort.SliceStable(o.Plan.Lines, func(i, j int) bool {
			return float64(o.Plan.Lines[i].Spent)/float64(o.Plan.Lines[i].Budgeted) > float64(o.Plan.Lines[j].Spent)/float64(o.Plan.Lines[j].Budgeted)
		})
		if len(o.Plan.Lines) > 5 {
			o.Plan.Lines = o.Plan.Lines[:5]
		}
	}
	fi := insights.ComputeFI(txs, cats, book, plan.LoadSettings(d), now)
	o.Emergency, o.FIProgress, o.YearsToFI = fi.Emergency, fi.Progress, fi.YearsToFI
	o.Anomalies = insights.Anomalies(txs, thisM, now)
	soon := now.AddDate(0, 0, 14).Format("2006-01-02")
	recurring, _, _ := insights.RecurringCosts(d, txs, now)
	var obligationCats []string // shown under "still to pay" already
	for _, c := range fixedCats {
		obligationCats = append(obligationCats, c...)
	}
	for _, r := range recurring {
		if r.Next >= today && r.Next <= soon && !within(r.Category, obligationCats) {
			o.Upcoming = append(o.Upcoming, r)
		}
	}
	sort.Slice(o.Upcoming, func(i, j int) bool { return o.Upcoming[i].Next < o.Upcoming[j].Next })
	// When each unpaid obligation is due: the first recurring cost this month
	// that falls under the line's categories.
	monthEnd := time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	for i := range o.Plan.Fixed {
		f := &o.Plan.Fixed[i]
		if f.Spent >= f.Budgeted {
			continue
		}
		for _, r := range recurring {
			if r.Next < today || r.Next > monthEnd || (f.Due != "" && r.Next >= f.Due) {
				continue
			}
			for _, c := range fixedCats[i] {
				if r.Category == c || strings.HasPrefix(r.Category, c+".") {
					f.Due = r.Next
				}
			}
		}
		if f.Due == "" {
			f.Due = dueFromHistory(txs, fixedCats[i], now)
		}
	}
	o.Plan.addEvents(txs, fixedCats, plan.LoadSettings(d).Salary(), now)
	o.Plan.Track = []MonthEnd{}
	for _, m := range track {
		if r := reports[m]; rerr == nil && len(r.FreeSpentByMonth) > 0 && r.IncomeActual > 0 {
			o.Plan.Track = append(o.Plan.Track, MonthEnd{m, r.SafeToSpend, r.FreeSpentByMonth[m] + r.FundOverdrawn})
		}
	}
	o.Cash = buildCashPlan(d, txs, &o.Plan, fixedCats, book, now)
	o.EmergencyPlan = buildEmergencyPlan(d, book, o.Emergency, o.Cash, now)
	o.EmergencyPlan.apply(&o.Emergency)
	o.Month.ProjectedSavingsRate, o.Month.ProjectedSaved = projectedRate(o, wealth.Loans(book, txs, now), fixedCats, now)
	budgetDiffs := 0
	if r := reports[thisM]; rerr == nil {
		for _, l := range r.Lines {
			if l.Suggestion != nil && l.Kind != "saving" {
				budgetDiffs++
			}
		}
	}
	plannedLate := []insights.Recurring{}
	if all, _, err := insights.RecurringAll(d, txs, now); err == nil {
		for _, r := range all {
			if r.Kind == "transfer" && r.Overdue && !r.Done {
				plannedLate = append(plannedLate, r)
			}
		}
	}
	defer func() {
		o.Actions = buildActions(o, budgetDiffs, plannedLate, now, moreActions(d, now, reports[thisM], o.EmergencyPlan)...)
	}()
	o.Checks = Checks(d, now)
	if now.Day() <= 7 {
		o.ReviewMonth = ledger.AddMonths(now, -1)
	}
	if now.Day() <= 10 {
		if c, err := Close(d, time.Date(now.Year(), now.Month()-1, 1, 0, 0, 0, 0, time.UTC).Format("2006-01"), now); err == nil && !c.Closed {
			o.Close = c
		}
	}
	rec, _ := ledger.List(d, ledger.Filter{Limit: 8})
	o.Recent = rec.Items
	return o, nil
}

// countUnreviewed adds the month's expenses still open in the bank inbox to
// the report's free spending (by day) and takes them off safe to spend.
// Rows a fixed obligation or a fund covers are left out — those are planned
// already — as are rows flagged as duplicates or own-account moves.
func countUnreviewed(d *sql.DB, r *plan.Report, month, today string) (money.Cents, int) {
	rows, err := d.Query(`SELECT date, amount, category, merchant FROM bank_inbox
		WHERE state='open' AND kind='expense' AND matched_tx_id IS NULL AND verdict NOT IN ('duplicate','internal')
		AND date >= ? AND date <= ?`, month+"-01", today)
	if err != nil {
		return 0, 0
	}
	defer rows.Close()
	var total money.Cents
	n := 0
	for rows.Next() {
		t := ledger.Tx{Kind: "expense"}
		if rows.Scan(&t.Date, &t.Amount, &t.Category, &t.Merchant) != nil || t.Amount <= 0 {
			continue
		}
		planned := false
		for _, l := range r.Lines {
			if (l.Kind == "fixed" || l.FundState != nil) && t.Category != "" && l.Matches(&t) {
				planned = true
				break
			}
		}
		if planned {
			continue
		}
		total += t.Amount
		n++
		if r.FreeSpentByDay[month] == nil {
			r.FreeSpentByDay[month] = map[int]money.Cents{}
		}
		r.FreeSpentByDay[month][dayFrom(t.Date)] += t.Amount
	}
	r.FreeSpentByMonth[month] += total
	r.SafeToSpend -= total
	return total, n
}

// fillDaily turns the month's free money into a daily allowance and pace.
func (p *PlanPulse) fillDaily(free map[string]money.Cents, everyday map[string]map[int]money.Cents, now time.Time) {
	month := now.Format("2006-01")
	dim := time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	day := now.Day()
	p.FreeSpent = free[month]
	p.DaysLeft = dim - day + 1
	if p.SafeToSpend > 0 {
		p.PerDayLeft = p.SafeToSpend / money.Cents(p.DaysLeft)
	}
	if day > 0 {
		p.AvgDay = p.FreeSpent / money.Cents(day)
	}
	var total, all money.Cents
	var days, months int
	for i := 1; i <= 6; i++ {
		m := time.Date(now.Year(), now.Month()-time.Month(i), 1, 0, 0, 0, 0, time.UTC)
		// A typical month is everyday spending: one-offs (a single payment
		// of €250 or more) are left out so one big dinner doesn't set the pace.
		byDay, ok := everyday[m.Format("2006-01")]
		if !ok {
			if _, any := free[m.Format("2006-01")]; !any {
				continue
			}
		}
		for _, v := range byDay {
			total += v
		}
		all += free[m.Format("2006-01")]
		months++
		days += time.Date(m.Year(), m.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	}
	if days > 0 {
		p.TypicalDay = total / money.Cents(days)
		p.TypicalOneOffs = (all - total) / money.Cents(months)
	}
}

// dueFromHistory guesses this month's due date for an obligation with no
// detected rhythm (mortgage interest: no merchant, a new amount every month)
// from the day of its last payment in the past two months; "" if unknown or
// that day has already passed.
// nextMonthDue is the day next month an obligation is due, from the day it
// was last paid (last two months); "" when it hasn't been paid lately.
func nextMonthDue(txs []ledger.Tx, cats []string, now time.Time) string {
	since := now.AddDate(0, -2, 0).Format("2006-01-02")
	last := ""
	for i := range txs {
		t := &txs[i]
		if t.Date >= since && t.Date > last && t.Kind != "income" && within(t.Category, cats) {
			last = t.Date
		}
	}
	if last == "" {
		return ""
	}
	day, _ := time.Parse("2006-01-02", last)
	dim := time.Date(now.Year(), now.Month()+2, 0, 0, 0, 0, 0, time.UTC).Day()
	return time.Date(now.Year(), now.Month()+1, min(day.Day(), dim), 0, 0, 0, 0, time.UTC).Format("2006-01-02")
}

func dueFromHistory(txs []ledger.Tx, cats []string, now time.Time) string {
	since := now.AddDate(0, -2, 0).Format("2006-01-02")
	thisMonth := now.Format("2006-01")
	last := ""
	for i := range txs {
		t := &txs[i]
		if t.Date < since || t.Date[:7] == thisMonth || t.Date <= last {
			continue
		}
		for _, c := range cats {
			if t.Category == c || strings.HasPrefix(t.Category, c+".") {
				last = t.Date
			}
		}
	}
	if last == "" {
		return ""
	}
	day, _ := time.Parse("2006-01-02", last)
	dim := time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	d := min(day.Day(), dim)
	if d < now.Day() {
		return ""
	}
	return time.Date(now.Year(), now.Month(), d, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
}

// fillTimeline lays this month's free spending out by day, next to the
// typical month: for each day, the average of the last six complete months'
// cumulative free spending by that day (shorter months count their total).
func (p *PlanPulse) fillTimeline(byDay, everyday map[string]map[int]money.Cents, now time.Time) {
	month := now.Format("2006-01")
	dim := time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	var prev []string
	for i := 1; i <= 6; i++ {
		m := time.Date(now.Year(), now.Month()-time.Month(i), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
		if byDay[m] != nil {
			prev = append(prev, m)
		}
	}
	cumPrev := make([]money.Cents, len(prev))
	var cum money.Cents
	p.Days = make([]DayPoint, 0, dim)
	for d := 1; d <= dim; d++ {
		pt := DayPoint{Day: d}
		if d <= now.Day() {
			pt.Spent = byDay[month][d]
			cum += pt.Spent
			c := cum
			pt.Cum = &c
		}
		var sum money.Cents
		for i, m := range prev {
			cumPrev[i] += everyday[m][d]
			sum += cumPrev[i]
		}
		if len(prev) > 0 {
			pt.Typical = sum / money.Cents(len(prev))
		}
		p.Days = append(p.Days, pt)
	}
	p.forecast(now, len(prev) > 0)
}

// forecast spends the rest of the month the way your typical month does:
// its everyday curve after today plus a pro-rata share of its one-offs
// (today counts as already spent). With no history, this month's pace.
func (p *PlanPulse) forecast(now time.Time, history bool) {
	dim, today := len(p.Days), now.Day()
	if today < 1 || today > dim {
		return
	}
	cum := *p.Days[today-1].Cum
	base := p.Days[today-1].Typical
	var rest money.Cents
	for d := today; d <= dim; d++ {
		ahead := money.Cents(d - today)
		if history {
			rest = p.Days[d-1].Typical - base + p.TypicalOneOffs*ahead/money.Cents(dim)
		} else {
			rest = p.AvgDay * ahead
		}
		v := cum + rest
		p.Days[d-1].Proj = &v
		if p.RunOutDay == 0 && p.SafeToSpend > 0 && rest > p.SafeToSpend {
			p.RunOutDay = d
		}
	}
	p.ExpectedRest = rest
	if dim > today {
		p.ExpectedDay = rest / money.Cents(dim-today)
	}
	p.ProjectedLeft = p.SafeToSpend - rest
	p.ProjectedBeforeFunds = p.ProjectedLeft + p.FundSetAside
	p.FundsShortfall = min(p.FundSetAside, max(0, -p.ProjectedLeft))
}

// addEvents dates what happens to the month's money: each fixed obligation
// (paid, or when it is due) and each day this month's income arrived.
func (p *PlanPulse) addEvents(txs []ledger.Tx, fixedCats [][]string, salary []plan.SalaryRule, now time.Time) {
	month := now.Format("2006-01")
	in := func(cat string, cats []string) bool {
		for _, c := range cats {
			if cat == c || strings.HasPrefix(cat, c+".") {
				return true
			}
		}
		return false
	}
	income := map[int]money.Cents{}
	for i := range txs {
		t := &txs[i]
		if t.Date[:7] != month {
			continue
		}
		// Income the plan counts in this month (a salary landing on the 1st
		// belongs to the month before, as everywhere else).
		if t.Kind == "income" && ledger.Top(t.Category) != "refunds" && plan.FlowDate(t, salary)[:7] == month {
			income[dayFrom(t.Date)] += t.Amount
		}
		for j := range p.Fixed {
			if j < len(fixedCats) && t.Kind != "income" && in(t.Category, fixedCats[j]) && t.Date > p.Fixed[j].Paid {
				p.Fixed[j].Paid = t.Date
			}
		}
	}
	for _, f := range p.Fixed {
		switch {
		case f.Spent >= f.Budgeted && f.Paid != "":
			p.Events = append(p.Events, MonthEvent{Day: dayFrom(f.Paid), Kind: "fixed", Label: f.Name, Amount: f.Spent, Done: true})
		case f.Due != "":
			p.Events = append(p.Events, MonthEvent{Day: dayFrom(f.Due), Kind: "fixed", Label: f.Name, Amount: f.Budgeted - f.Spent})
		}
	}
	for d, v := range income {
		p.Events = append(p.Events, MonthEvent{Day: d, Kind: "income", Label: "Income", Amount: v, Done: true})
	}
	sort.Slice(p.Events, func(i, j int) bool {
		return p.Events[i].Day < p.Events[j].Day || p.Events[i].Day == p.Events[j].Day && p.Events[i].Label < p.Events[j].Label
	})
}

func dayFrom(date string) int {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return 0
	}
	return t.Day()
}

// projectedRate is this month's savings rate at month end, and the euros
// kept: income (the plan's, or what came if more) less spending so far, the
// fixed lines still to pay — without the loan principal due later this
// month when a fixed line pays the loan (principal is saving, not spending)
// — and the rest of the month at the usual pace (the pulse's ExpectedRest).
// nil without a plan income.
func projectedRate(o *Overview, loans []wealth.LoanView, fixedCats [][]string, now time.Time) (*float64, money.Cents) {
	p := o.Plan
	in := max(o.Month.Income, p.IncomeBase)
	if in <= 0 {
		return nil, 0
	}
	paysLoan := false
	for _, cs := range fixedCats {
		for _, c := range cs {
			paysLoan = paysLoan || c == "transfer.debt" || c == "transfer"
		}
	}
	end := time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	var principalDue money.Cents
	for _, l := range loans {
		if paysLoan && l.NextDate >= now.Format("2006-01-02") && l.NextDate <= end {
			principalDue += l.NextPrincipal
		}
	}
	unpaid := max(0, p.FixedPlanned-p.FixedSpent)
	fixedDue := unpaid - min(principalDue, unpaid)
	kept := in - (o.Month.Spending + fixedDue + max(0, p.ExpectedRest))
	r := math.Round(kept.Float()/in.Float()*1000) / 1000
	return &r, kept
}
