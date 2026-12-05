// Package plan holds the monthly plan: budget lines (fixed obligations,
// spending envelopes, saving targets), sinking funds and trips.
package plan

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"ft/internal/db"
	"ft/internal/ledger"
	"ft/internal/money"
)

type Step struct {
	FromMonth string      `json:"from_month"` // '' = since forever
	Amount    money.Cents `json:"amount"`
}

type Budget struct {
	ID         int64       `json:"id"`
	Name       string      `json:"name"`
	Kind       string      `json:"kind"` // fixed | spending | saving
	Categories []string    `json:"categories"`
	Tag        string      `json:"tag"`
	Period     string      `json:"period"` // monthly | yearly
	Fund       bool        `json:"fund"`
	StartMonth string      `json:"start_month"`
	Archived   bool        `json:"archived"`
	Sort       int         `json:"sort"`
	Amount     money.Cents `json:"amount"` // current amount (latest step)
	Steps      []Step      `json:"steps"`
	// Planned: what planned one-offs put on the line, by month, and the
	// items themselves (filled in by List).
	Planned      map[string]money.Cents `json:"-"`
	PlannedItems []PlannedItem          `json:"-"`
}

// LimitFor is the line's limit in month ym: its amount from the steps plus
// the planned one-offs that month (a yearly line: in that year) — €250 for
// dating plus €430 for the Christmas present is €680 in December.
func (b Budget) LimitFor(ym string) money.Cents {
	amount := b.AmountFor(ym)
	if b.Period == "yearly" {
		for m, v := range b.Planned {
			if len(ym) >= 4 && len(m) >= 4 && m[:4] == ym[:4] {
				amount += v
			}
		}
		return amount
	}
	return amount + b.Planned[ym]
}

// Matches reports whether a transaction counts toward the line.
func (b Budget) Matches(t *ledger.Tx) bool {
	switch b.Kind {
	case "spending":
		if t.Kind != "expense" {
			return false
		}
	case "saving":
		if t.Kind != "transfer" {
			return false
		}
	case "fixed":
		if t.Kind == "income" {
			return false
		}
	}
	if b.Tag != "" && !containsTag(t.Tags, b.Tag) {
		return false
	}
	if len(b.Categories) == 0 {
		return b.Tag != ""
	}
	for _, c := range b.Categories {
		if t.Category == c || strings.HasPrefix(t.Category, c+".") {
			return true
		}
	}
	return false
}

func containsTag(tags []string, t string) bool {
	for _, x := range tags {
		if x == t {
			return true
		}
	}
	return false
}

// FundIn reports whether the line works as a fund in month ym. Before its
// start month a fund has set nothing aside, so it is a plain monthly line:
// a €901 October car repair under a fund starting in November must still
// come out of October's left to spend, not vanish into a fund that is empty.
func (b Budget) FundIn(ym string) bool {
	return b.Fund && (b.StartMonth == "" || ym >= b.StartMonth)
}

// AmountFor resolves the line's amount in a month from its steps.
func (b Budget) AmountFor(ym string) money.Cents {
	if len(b.Steps) == 0 {
		return b.Amount
	}
	amount, found := b.Steps[0].Amount, false
	for _, s := range b.Steps {
		if s.FromMonth <= ym {
			amount, found = s.Amount, true
		}
	}
	if !found {
		return b.Steps[0].Amount
	}
	return amount
}

// MonthlyShare is what the line claims of one month.
func (b Budget) MonthlyShare(amount money.Cents) money.Cents {
	if b.Period == "yearly" {
		return amount / 12
	}
	return amount
}

func List(q *sql.DB, includeArchived bool) ([]Budget, error) {
	rows, err := q.Query(`SELECT id,name,kind,category,tag,period,fund,start_month,archived,sort FROM budgets ORDER BY archived, sort, id`)
	if err != nil {
		return nil, err
	}
	var out []Budget
	for rows.Next() {
		var b Budget
		var cats string
		if err := rows.Scan(&b.ID, &b.Name, &b.Kind, &cats, &b.Tag, &b.Period, &b.Fund, &b.StartMonth, &b.Archived, &b.Sort); err != nil {
			rows.Close()
			return nil, err
		}
		for _, c := range strings.Split(cats, ",") {
			if c = strings.TrimSpace(c); c != "" {
				b.Categories = append(b.Categories, c)
			}
		}
		if b.Categories == nil {
			b.Categories = []string{}
		}
		if !b.Archived || includeArchived {
			out = append(out, b)
		}
	}
	rows.Close()
	steps, err := q.Query(`SELECT budget_id, from_month, amount FROM budget_amounts ORDER BY budget_id, from_month`)
	if err != nil {
		return nil, err
	}
	defer steps.Close()
	byID := map[int64][]Step{}
	for steps.Next() {
		var id int64
		var s Step
		steps.Scan(&id, &s.FromMonth, &s.Amount)
		byID[id] = append(byID[id], s)
	}
	for i := range out {
		out[i].Steps = byID[out[i].ID]
		if out[i].Steps == nil {
			out[i].Steps = []Step{}
		}
		if n := len(out[i].Steps); n > 0 {
			out[i].Amount = out[i].Steps[n-1].Amount
		}
	}
	items, err := ListPlanned(q)
	if err != nil {
		return nil, err
	}
	byLine := plannedByLine(items)
	for i := range out {
		out[i].Planned = byLine[out[i].ID]
		for _, p := range items {
			if p.LineID == out[i].ID {
				p.Line = out[i].Name
				out[i].PlannedItems = append(out[i].PlannedItems, p)
			}
		}
	}
	return out, nil
}

// Save creates or updates a budget line. When FromMonth is set the amount
// applies from that month on (history before it keeps its old amount);
// otherwise it replaces the amount everywhere.
func Save(d *sql.DB, b *Budget, fromMonth string) error {
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" {
		return errors.New("name is required")
	}
	switch b.Kind {
	case "fixed", "spending", "saving":
	default:
		return errors.New("kind must be fixed, spending or saving")
	}
	if len(b.Categories) == 0 && b.Tag == "" {
		return errors.New("match a category or a tag")
	}
	if b.Period != "yearly" {
		b.Period = "monthly"
	}
	if b.Kind != "spending" {
		b.Fund = false
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cats := strings.Join(b.Categories, ",")
	if b.ID == 0 {
		res, err := tx.Exec(`INSERT INTO budgets(name,kind,category,tag,period,fund,start_month,archived,sort,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			b.Name, b.Kind, cats, b.Tag, b.Period, b.Fund, b.StartMonth, b.Archived, b.Sort, db.Now())
		if err != nil {
			return err
		}
		b.ID, _ = res.LastInsertId()
		fromMonth = ""
	} else if _, err := tx.Exec(`UPDATE budgets SET name=?,kind=?,category=?,tag=?,period=?,fund=?,start_month=?,archived=?,sort=? WHERE id=?`,
		b.Name, b.Kind, cats, b.Tag, b.Period, b.Fund, b.StartMonth, b.Archived, b.Sort, b.ID); err != nil {
		return err
	}
	// A line that is archived or no longer spending can't pay for a goal:
	// the goal goes back to the month's left over, in the forecast too.
	if b.Archived || b.Kind != "spending" {
		if _, err := tx.Exec(`UPDATE goals SET funding_line_id=0 WHERE funding_line_id=?`, b.ID); err != nil {
			return err
		}
	}
	if fromMonth == "" {
		if _, err := tx.Exec(`DELETE FROM budget_amounts WHERE budget_id=?`, b.ID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO budget_amounts(budget_id,from_month,amount) VALUES(?,?,?)`, b.ID, fromMonth, int64(b.Amount)); err != nil {
		return err
	}
	return tx.Commit()
}

// Delete removes a line and its planned one-offs; goals it funded go back
// to being funded from the month's left over.
func Delete(d *sql.DB, id int64) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM budgets WHERE id=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE goals SET funding_line_id=0 WHERE funding_line_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM planned_items WHERE line_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// Settings drive the income base the plan measures against.
type Settings struct {
	IncomeMode   string      `json:"income_mode"` // median | manual | gross
	ManualIncome money.Cents `json:"manual_income"`
	GrossSalary  money.Cents `json:"gross_salary"`
	// GrossChanges: a new salary from a month on (a raise, a new job), so a
	// change planned for December doesn't rewrite October or the past.
	GrossChanges      []GrossChange `json:"gross_changes,omitempty"`
	MonthlyDeductions money.Cents   `json:"monthly_deductions"`
	// FI planning
	TargetAge       int         `json:"target_age"`
	BirthYear       int         `json:"birth_year"`
	FIMonthlySpend  money.Cents `json:"fi_monthly_spend"` // target spend in FI; 0 = use trailing 12-month spend
	WithdrawalRate  float64     `json:"withdrawal_rate"`  // e.g. 4
	ExpectedReturn  float64     `json:"expected_return"`  // real, % p.a.
	EmergencyMonths float64     `json:"emergency_months"`
	// EmergencyExcludeCash: notes and coins (Cash accounts) don't count
	// toward the emergency fund — only money in the bank does.
	EmergencyExcludeCash bool `json:"emergency_exclude_cash,omitempty"`
	// Which month salary counts in, and when payday is. Each rule applies to
	// salary booked on or after From: one paid on day ≤ PaidByDay counts for
	// the previous month, unless InMonth says it counts in the month it
	// arrives. A new job gets a new rule from its start date.
	SalaryRules []SalaryRule `json:"salary_rules"`
	// Where salary is paid into ("" = the account the last salary went to).
	SalaryAccount string `json:"salary_account"`
	// Buffers: what each everyday account should never drop below, by
	// account id. Missing or 0 = worked out from the account's history.
	Buffers map[string]money.Cents `json:"buffers,omitempty"`
}

type GrossChange struct {
	From  string      `json:"from"` // YYYY-MM
	Gross money.Cents `json:"gross"`
}

// GrossFor is the gross salary for a month: the latest change from that
// month or before, else GrossSalary.
func (s Settings) GrossFor(month string) money.Cents {
	g, from := s.GrossSalary, ""
	for _, c := range s.GrossChanges {
		if c.From <= month && c.From >= from {
			g, from = c.Gross, c.From
		}
	}
	return g
}

type SalaryRule struct {
	From      string `json:"from"`        // YYYY-MM-DD; "" = since always
	PaidByDay int    `json:"paid_by_day"` // the day salary is paid by; 0 = unknown, and it counts in the month it arrives
	// InMonth: salary counts in the month it arrives even when paid by
	// PaidByDay, which then only says when payday is (cash until payday, the
	// calendar). For pay on the 5th–10th: the pay and the saving and
	// investing done from it land in the same month, as the bank shows them.
	// Before this, the only way to count pay in its own month was
	// PaidByDay 0, which also lost the payday — Cash until payday vanished.
	InMonth bool `json:"in_month,omitempty"`
}

// Shift is the day up to which a salary paid early in a month counts for
// the month before (0 = it never does).
func (r SalaryRule) Shift() int {
	if r.InMonth {
		return 0
	}
	return r.PaidByDay
}

// DefaultSalaryRules: month-end payroll booked on the 1st–3rd.
var DefaultSalaryRules = []SalaryRule{{From: "", PaidByDay: 3}}

// Salary returns the rules in force (the default when none were saved).
func (s Settings) Salary() []SalaryRule {
	if len(s.SalaryRules) == 0 {
		return DefaultSalaryRules
	}
	return s.SalaryRules
}

// FlowDate is the date a transaction counts on in cash flow: its booking date,
// except salary paid in the first days of a month (per the rule in force on the
// booking date), which counts on the last day of the month before.
func FlowDate(t *ledger.Tx, rules []SalaryRule) string {
	if t.Kind != "income" || ledger.Top(t.Category) != "salary" || len(t.Date) != 10 {
		return t.Date
	}
	by := paidBy(t.Date, rules)
	d, err := time.Parse("2006-01-02", t.Date)
	if err != nil || by <= 0 || d.Day() > by {
		return t.Date
	}
	return time.Date(d.Year(), d.Month(), 0, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
}

// paidBy is how far into a month a salary paid on date (YYYY-MM-DD) still
// counts for the month before, under the rule in force that day.
func paidBy(date string, rules []SalaryRule) int {
	by, from := 0, ""
	for _, r := range rules {
		if r.From <= date && r.From >= from {
			by, from = r.Shift(), r.From
		}
	}
	return by
}

// SalarySettled: month (YYYY-MM) is over and the days in which its salary
// may still arrive (the rule's paid-by day of the next month) have passed.
func SalarySettled(month string, rules []SalaryRule, now time.Time) bool {
	first, err := time.Parse("2006-01", month)
	if err != nil {
		return false
	}
	next := first.AddDate(0, 1, 0)
	by := paidBy(next.Format("2006-01-02"), rules)
	return now.Format("2006-01-02") >= next.AddDate(0, 0, by).Format("2006-01-02")
}

// SalaryDue is the last day month's salary may still arrive and count for
// it: the rule's paid-by day of the next month, or the month's own last day
// when the rule counts no early pay back.
func SalaryDue(month string, rules []SalaryRule) string {
	first, err := time.Parse("2006-01", month)
	if err != nil {
		return ""
	}
	next := first.AddDate(0, 1, 0)
	return next.AddDate(0, 0, paidBy(next.Format("2006-01-02"), rules)-1).Format("2006-01-02")
}

// PaysFor is the month a salary paid in payMonth is for: the month before
// when the rule in force counts early-month pay for it.
func PaysFor(payMonth string, rules []SalaryRule) string {
	if paidBy(payMonth+"-01", rules) > 0 {
		return addMonths(payMonth, -1)
	}
	return payMonth
}

// PayInMonth: a salary paid in month counts in that month — by the rule in
// force at the month's end, so a new job's rule that starts mid-month (the
// "New job" button dates it today) already covers its first pay.
func PayInMonth(month string, rules []SalaryRule) bool {
	return paidBy(monthEnd(month), rules) == 0
}

func monthEnd(month string) string {
	t, err := time.Parse("2006-01", month)
	if err != nil {
		return month + "-28"
	}
	return t.AddDate(0, 1, -1).Format("2006-01-02")
}

// SalaryChangeNote explains a month at a switch between counting pay for
// the month before and counting it in the month it arrives — the one month
// that gets no pay or two, so its savings rate and plan result read wrong
// without a word. "" for any other month.
func SalaryChangeNote(month string, rules []SalaryRule) string {
	// Early pay in a month (by the 15th at most) is governed by the rule in
	// force then: compare this month's with next month's.
	next := addMonths(month, 1)
	before, after := paidBy(month+"-15", rules), paidBy(next+"-15", rules)
	name := next
	if t, err := time.Parse("2006-01", next); err == nil {
		name = t.Format("January")
	}
	switch {
	case before > 0 && after == 0:
		return "Pay schedule changed: from " + name + " pay counts in the month it arrives, so the pay that came early in " + name + " counts there, not here. This month's income and savings rate read low — a one-off, not overspending."
	case before == 0 && after > 0:
		return fmt.Sprintf("Pay schedule changed: from %s pay arriving by day %d counts for the month before, so this month gets two pays — income reads high.", name, after)
	}
	return ""
}

// MaxSalaryDays is how far past a period to load so late salary reaches it.
func MaxSalaryDays(rules []SalaryRule) int {
	n := 0
	for _, r := range rules {
		if r.Shift() > n {
			n = r.Shift()
		}
	}
	return n
}

// ValidSalaryRules checks what the owner saved.
func ValidSalaryRules(rules []SalaryRule) error {
	for _, r := range rules {
		if r.PaidByDay < 0 || r.PaidByDay > 15 {
			return fmt.Errorf("salary paid by day must be 0–15, got %d", r.PaidByDay)
		}
		if r.From != "" {
			if _, err := time.Parse("2006-01-02", r.From); err != nil {
				return fmt.Errorf("invalid date %q", r.From)
			}
		}
	}
	return nil
}

func LoadSettings(q interface{ QueryRow(string, ...any) *sql.Row }) Settings {
	s := Settings{IncomeMode: "median", WithdrawalRate: 4, ExpectedReturn: 5, EmergencyMonths: 3}
	var raw string
	if q.QueryRow(`SELECT value FROM settings WHERE key='plan'`).Scan(&raw) == nil {
		json.Unmarshal([]byte(raw), &s)
	}
	if s.WithdrawalRate <= 0 {
		s.WithdrawalRate = 4
	}
	if s.EmergencyMonths <= 0 {
		s.EmergencyMonths = 3
	}
	return s
}

func SaveSettings(e interface {
	Exec(string, ...any) (sql.Result, error)
}, s Settings) error {
	raw, _ := json.Marshal(s)
	_, err := e.Exec(`INSERT OR REPLACE INTO settings(key,value) VALUES('plan',?)`, string(raw))
	return err
}

// LTNetSalary estimates Lithuanian take-home pay (2026 employee rates):
// Sodra 19.5%, GPM 20% on (gross − NPD), NPD tapering from €747 by 0.49 of
// each euro above MMA (€1,038).
//
// The sum is exact: every rate is a whole number of thousandths, so it is
// worked in 1/1000-cent units and rounded to the cent once at the end, the
// way the float version this replaced rounded its result.
func LTNetSalary(gross, deductions money.Cents) money.Cents {
	const unit = 1000 // sub-cent units per cent
	const mma, npdMax = 103800, 74700
	g := int64(gross) * unit
	sodra := int64(gross) * 195 // 19.5%
	npd := int64(npdMax) * unit
	if gross > mma {
		npd = max(0, npd-int64(gross-mma)*490) // 0.49 per euro above MMA
	}
	gpm := max(0, (g-npd)/5) // 20%; g−npd is a multiple of 5 (unit and 490 are)
	net := g - sodra - gpm - int64(deductions)*unit
	return money.Cents(roundDiv(net, unit))
}

// roundDiv is n/d rounded half away from zero, like math.Round.
func roundDiv(n, d int64) int64 {
	if n < 0 {
		return -((-n + d/2) / d)
	}
	return (n + d/2) / d
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	m := len(s) / 2
	if len(s)%2 == 1 {
		return s[m]
	}
	return (s[m-1] + s[m]) / 2
}
