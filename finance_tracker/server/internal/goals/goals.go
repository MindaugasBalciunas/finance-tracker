// Package goals is the wish list: things saved up for in priority order,
// funded from what is left at month end — after paying yourself first
// (investing, pensions, mortgage principal) and every obligation and expense.
// Goals are earmarks on savings; nothing here moves money between accounts.
package goals

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"ft/internal/db"
	"ft/internal/decisions"
	"ft/internal/insights"
	"ft/internal/ledger"
	"ft/internal/money"
	"ft/internal/plan"
	"ft/internal/wealth"
)

type Goal struct {
	ID         int64       `json:"id"`
	Name       string      `json:"name"`
	Target     money.Cents `json:"target"` // 0 = price not set yet: listed, not funded
	Priority   int         `json:"priority"`
	TargetDate string      `json:"target_date"`
	Note       string      `json:"note"`
	URL        string      `json:"url"`
	// Tag trip:<name> makes the goal a planned trip: spending tagged with it
	// (flights booked early, then the trip) is Spent against what was saved.
	Tag   string      `json:"tag"`
	Spent money.Cents `json:"spent,omitempty"`
	// Planned: planned one-offs carrying the tag (the Italy balance,
	// lessons, ferry and rental on Travel and Leisure). Their lines pay
	// them, so they come off what the goal still needs (still to save here,
	// still to pay in the forecasts: the same planned one-offs in both).
	Planned   money.Cents `json:"planned,omitempty"`
	Status    string      `json:"status"` // active | bought (done; travelled for a trip) | dropped
	DoneOn    string      `json:"done_on"`
	Saved     money.Cents `json:"saved"`
	Remaining money.Cents `json:"remaining"`
	// ETA: the month the goal is fully funded at the average left over,
	// filling goals in priority order ("" = no surplus to go on).
	ETA string `json:"eta,omitempty"`
	// PerMonth needed to reach the target by TargetDate.
	PerMonth money.Cents `json:"per_month,omitempty"`
	// Outlook says plainly whether it will happen: on track for its date,
	// late (when instead, and what a month it would take), or not funding
	// at all — counting every goal ahead of it in priority.
	Outlook *Outlook `json:"outlook,omitempty"`
	// Held: where the saved money sits — set aside in savings accounts.
	Held []Held `json:"held,omitempty"`
	// FundingLineID: the budget line whose fund pays for the goal (Travel
	// for a trip), 0 = funded from what is left over at month end. A linked
	// goal counts the fund toward its price, takes nothing from the left
	// over, and the forecast doesn't add it on top of the line.
	FundingLineID int64     `json:"funding_line_id"`
	Fund          *GoalFund `json:"fund,omitempty"`
}

// GoalFund is a linked goal's side of its budget line: the line, the part
// of the line's fund counted toward this goal, and what the line adds a
// month.
type GoalFund struct {
	LineID       int64       `json:"line_id"`
	Line         string      `json:"line"`
	Held         money.Cents `json:"held"`
	Contribution money.Cents `json:"contribution"`
}

// Held is part of a goal's money set aside in one account.
type Held struct {
	AccountID string      `json:"account_id"`
	Name      string      `json:"name"`
	Amount    money.Cents `json:"amount"`
}

// Pot is a savings account with what the wish list has set aside in it.
type Pot struct {
	AccountID string      `json:"account_id"`
	Name      string      `json:"name"`
	Balance   money.Cents `json:"balance"`
	SetAside  money.Cents `json:"set_aside"` // held for active goals
	Free      money.Cents `json:"free"`      // balance not spoken for
}

type Outlook struct {
	Tone string      `json:"tone"` // good | warn | bad
	Text string      `json:"text"`
	Gap  money.Cents `json:"gap,omitempty"` // more left over a month that would make its date
}

type Move struct {
	ID        int64       `json:"id"`
	GoalID    int64       `json:"goal_id"`
	Month     string      `json:"month"`
	Amount    money.Cents `json:"amount"`
	Kind      string      `json:"kind"`
	Note      string      `json:"note"`
	AccountID string      `json:"account_id"` // the account it is set aside in ("" = not tied to one)
	CreatedAt string      `json:"created_at"`
}

// List returns every goal: active ones by priority, then bought/dropped.
func List(d *sql.DB) ([]Goal, error) { return ListAt(d, time.Now()) }

// ListAt is List with the clock: planned one-offs count from now's month.
func ListAt(d *sql.DB, now time.Time) ([]Goal, error) {
	rows, err := d.Query(`SELECT g.id,g.name,g.target,g.priority,g.target_date,g.note,g.url,g.tag,g.status,g.done_on,g.funding_line_id,
		COALESCE((SELECT SUM(amount) FROM goal_moves m WHERE m.goal_id=g.id),0)
		FROM goals g ORDER BY g.status='active' DESC, g.priority, g.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Goal{}
	for rows.Next() {
		var g Goal
		if err := rows.Scan(&g.ID, &g.Name, &g.Target, &g.Priority, &g.TargetDate, &g.Note, &g.URL, &g.Tag, &g.Status, &g.DoneOn, &g.FundingLineID, &g.Saved); err != nil {
			return nil, err
		}
		g.Remaining = max(0, g.Target-g.Saved)
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	held, err := heldBy(d)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Held = held[out[i].ID]
	}
	// Trips: what has been spent under the tag so far (expenses − refunds),
	// and what planned one-offs under it will pay.
	goalTags := map[string]bool{}
	for _, g := range out {
		if g.Tag != "" {
			goalTags[g.Tag] = true
		}
	}
	var items []plan.PlannedItem
	if len(goalTags) > 0 {
		all, err := plan.ListPlanned(d)
		if err != nil {
			return nil, err
		}
		live, err := plan.List(d, false) // archived lines pay nothing any more
		if err != nil {
			return nil, err
		}
		onLine := map[int64]bool{}
		for _, b := range live {
			onLine[b.ID] = true
		}
		for _, p := range all {
			if !onLine[p.LineID] {
				continue
			}
			for _, t := range p.Tags {
				if goalTags[t] {
					items = append(items, p)
					break
				}
			}
		}
	}
	// Matched payments, read once: only those of items under a goal's tag.
	var ids []int64
	for _, p := range items {
		if p.Status == "matched" {
			ids = append(ids, p.MatchedTxIDs...)
		}
	}
	paid, err := ledger.ByIDs(d, ids)
	if err != nil {
		return nil, err
	}
	txByID := func(id int64) *ledger.Tx { return paid[id] }
	// The same window as the forecasts: this month on. One overdue and
	// never matched is no longer counted (the trip has spent under its tag
	// by then, or the item is stale).
	byTag := plan.PlannedByTag(items, txByID, now.Format("2006-01"))
	paidByTag := plan.PaidUnderTag(items, txByID)
	for i := range out {
		if out[i].Tag == "" {
			continue
		}
		txs, err := ledger.All(d, ledger.Filter{Tags: []string{out[i].Tag}})
		if err != nil {
			return nil, err
		}
		for _, t := range txs {
			switch t.Kind {
			case "expense":
				out[i].Spent += t.Amount
			case "income":
				out[i].Spent -= t.Amount
			}
		}
		out[i].Planned = byTag[out[i].Tag]
		// A planned one-off paid under the tag was its line's money too: it
		// stays off what is still to save (the Novaturas balance matched in
		// January doesn't put €1,636 back on). A fund-linked goal counts
		// Spent instead (linkFunds).
		out[i].Remaining = max(0, out[i].Remaining-out[i].Planned-paidByTag[out[i].Tag])
	}
	return out, nil
}

func Get(d *sql.DB, id int64) (Goal, error) {
	all, err := List(d)
	if err != nil {
		return Goal{}, err
	}
	for _, g := range all {
		if g.ID == id {
			return g, nil
		}
	}
	return Goal{}, errors.New("no goal with that id")
}

// Save creates (ID 0, appended last in priority) or updates a goal.
func Save(d *sql.DB, g *Goal) error {
	g.Name = strings.TrimSpace(g.Name)
	if g.Name == "" || len(g.Name) > 120 || len(g.Note) > 1000 || len(g.URL) > 500 {
		return errors.New("name the goal (and keep the note and link short)")
	}
	if g.Target < 0 {
		return errors.New("the price can't be negative")
	}
	if g.TargetDate != "" {
		if _, err := time.Parse("2006-01-02", g.TargetDate); err != nil {
			return errors.New("target date is YYYY-MM-DD")
		}
	}
	if g.URL != "" && !strings.HasPrefix(g.URL, "https://") && !strings.HasPrefix(g.URL, "http://") {
		return errors.New("the link must start with https://")
	}
	if g.Tag != "" {
		raw := strings.TrimSpace(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(g.Tag)), "trip:"))
		name := ""
		if raw != "" {
			name = strings.ReplaceAll(strings.Trim(ledger.SlugID(raw), "_"), "_", "-")
		}
		if name == "" {
			return errors.New("name the trip")
		}
		g.Tag = "trip:" + name
	}
	if g.Status == "" {
		g.Status = "active"
	}
	// The line is checked when the link is made or changed; an unchanged
	// link never blocks saving the goal (marking it bought, renaming it).
	var stored int64
	if g.ID != 0 {
		d.QueryRow(`SELECT funding_line_id FROM goals WHERE id=?`, g.ID).Scan(&stored)
	}
	if g.FundingLineID != 0 && g.FundingLineID != stored {
		var kind string
		var archived bool
		if err := d.QueryRow(`SELECT kind, archived FROM budgets WHERE id=?`, g.FundingLineID).Scan(&kind, &archived); err != nil || archived || kind != "spending" {
			return errors.New("fund the goal from a spending line in the plan")
		}
	}
	switch g.Status {
	case "active":
		g.DoneOn = ""
	case "bought", "dropped":
		if g.DoneOn == "" {
			g.DoneOn = time.Now().Format("2006-01-02")
		}
	default:
		return errors.New("status is active, bought or dropped")
	}
	now := db.Now()
	if g.ID == 0 {
		d.QueryRow(`SELECT COALESCE(MAX(priority),0)+1 FROM goals`).Scan(&g.Priority)
		res, err := d.Exec(`INSERT INTO goals(name,target,priority,target_date,note,url,tag,status,done_on,funding_line_id,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
			g.Name, g.Target, g.Priority, g.TargetDate, g.Note, g.URL, g.Tag, g.Status, g.DoneOn, g.FundingLineID, now, now)
		if err != nil {
			return err
		}
		g.ID, _ = res.LastInsertId()
		return nil
	}
	res, err := d.Exec(`UPDATE goals SET name=?,target=?,target_date=?,note=?,url=?,tag=?,status=?,done_on=?,funding_line_id=?,updated_at=? WHERE id=?`,
		g.Name, g.Target, g.TargetDate, g.Note, g.URL, g.Tag, g.Status, g.DoneOn, g.FundingLineID, now, g.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("no goal with that id")
	}
	// A goal that came from the decision journal carries its status back:
	// bought here asks "was it worth it?" there later.
	return decisions.GoalChanged(d, g.ID, g.Status, g.DoneOn)
}

func Delete(d *sql.DB, id int64) error {
	if _, err := d.Exec(`DELETE FROM goals WHERE id=?`, id); err != nil {
		return err
	}
	return decisions.GoalChanged(d, id, "", "")
}

// Reorder sets the priority: ids first to last; goals not named keep their
// relative order after them.
func Reorder(d *sql.DB, ids []int64) error {
	all, err := List(d)
	if err != nil {
		return err
	}
	seen := map[int64]bool{}
	order := []int64{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			order = append(order, id)
		}
	}
	for _, g := range all {
		if !seen[g.ID] {
			order = append(order, g.ID)
		}
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range order {
		if _, err := tx.Exec(`UPDATE goals SET priority=? WHERE id=?`, i+1, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AddMove puts money into a goal (or takes it out with a negative amount).
// A goal never holds less than €0.
func AddMove(d *sql.DB, m *Move) error {
	if _, err := time.Parse("2006-01", m.Month); err != nil {
		return errors.New("month is YYYY-MM")
	}
	if m.Amount == 0 {
		return errors.New("amount is required")
	}
	if m.Kind == "" {
		m.Kind = "manual"
	}
	g, err := Get(d, m.GoalID)
	if err != nil {
		return err
	}
	// One move at a time: two quick taps must not both pass the free check.
	moveMu.Lock()
	defer moveMu.Unlock()
	g, err = Get(d, m.GoalID)
	if err != nil {
		return err
	}
	if g.Saved+m.Amount < 0 {
		return errors.New("a goal can't hold less than €0")
	}
	var inAccounts money.Cents
	for _, h := range g.Held {
		inAccounts += h.Amount
	}
	if m.AccountID == "" && m.Amount < 0 && g.Saved-inAccounts+m.Amount < 0 {
		return fmt.Errorf("only %s of this goal isn't set aside in an account — release it from the account instead", eurS(g.Saved-inAccounts))
	}
	if m.AccountID != "" {
		a, err := ledger.GetAccount(d, m.AccountID)
		if err != nil || !potKind(a.Kind) || (a.Archived && m.Amount > 0) {
			return errors.New("set money aside in a savings, current or cash account you still use")
		}
		in := money.Cents(0)
		for _, h := range g.Held {
			if h.AccountID == m.AccountID {
				in = h.Amount
			}
		}
		switch {
		case m.Amount < 0 && in+m.Amount < 0:
			return fmt.Errorf("%s holds only %s for this goal", a.Name, eurS(in))
		case m.Amount > 0:
			if g.Status != "active" {
				return errors.New("set money aside for an active goal")
			}
			free, err := freeIn(d, a.ID, time.Now())
			if err != nil {
				return err
			}
			if m.Amount > free {
				return fmt.Errorf("%s has %s not set aside yet — less than %s", a.Name, eurS(free), eurS(m.Amount))
			}
		}
	}
	m.CreatedAt = db.Now()
	res, err := d.Exec(`INSERT INTO goal_moves(goal_id,month,amount,kind,note,account_id,created_at) VALUES(?,?,?,?,?,?,?)`, m.GoalID, m.Month, m.Amount, m.Kind, strings.TrimSpace(m.Note), m.AccountID, m.CreatedAt)
	if err != nil {
		return err
	}
	m.ID, _ = res.LastInsertId()
	return nil
}

func Moves(d *sql.DB, goalID int64) ([]Move, error) {
	rows, err := d.Query(`SELECT id,goal_id,month,amount,kind,note,account_id,created_at FROM goal_moves WHERE goal_id=? ORDER BY month DESC, id DESC`, goalID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Move{}
	for rows.Next() {
		var m Move
		rows.Scan(&m.ID, &m.GoalID, &m.Month, &m.Amount, &m.Kind, &m.Note, &m.AccountID, &m.CreatedAt)
		out = append(out, m)
	}
	return out, rows.Err()
}

// Month is one month's money after the strategy: income, then paying
// yourself first, then spending (obligations included) — the rest is what
// goals can be funded from.
type Month struct {
	Month     string      `json:"month"`
	Income    money.Cents `json:"income"`
	Invested  money.Cents `json:"invested"` // paid yourself first: investing, pensions, mortgage principal
	Spending  money.Cents `json:"spending"` // obligations and everyday spending
	LeftOver  money.Cents `json:"left_over"`
	Funded    money.Cents `json:"funded"`    // already put into goals for this month
	Available money.Cents `json:"available"` // left over not yet in goals
	Complete  bool        `json:"complete"`  // the month has ended
}

type Allocation struct {
	GoalID int64       `json:"goal_id"`
	Name   string      `json:"name"`
	Amount money.Cents `json:"amount"`
}

type Plan struct {
	Goals []Goal `json:"goals"`
	// Funding is the month being funded (last complete month by default),
	// with the suggested split by priority.
	Funding  Month        `json:"funding"`
	Proposal []Allocation `json:"proposal"`
	// History: the last six complete months; AvgLeftOver drives the ETAs.
	History     []Month     `json:"history"`
	AvgLeftOver money.Cents `json:"avg_left_over"`
	TotalSaved  money.Cents `json:"total_saved"`
	TotalNeeded money.Cents `json:"total_needed"`
	// Pots: savings accounts and what of each is set aside for goals.
	Pots []Pot `json:"pots"`
}

// Build computes the wish list for funding month ym ("" = last complete month).
func Build(d *sql.DB, ym string, now time.Time) (*Plan, error) {
	if ym == "" {
		ym = time.Date(now.Year(), now.Month()-1, 1, 0, 0, 0, 0, time.Local).Format("2006-01")
	}
	if _, err := time.Parse("2006-01", ym); err != nil {
		return nil, errors.New("month is YYYY-MM")
	}
	gs, err := ListAt(d, now)
	if err != nil {
		return nil, err
	}
	from := time.Date(now.Year(), now.Month()-7, 1, 0, 0, 0, 0, time.Local).Format("2006-01-02")
	if f := ym + "-01"; f < from {
		from = f
	}
	txs, err := ledger.All(d, ledger.Filter{From: from})
	if err != nil {
		return nil, err
	}
	cats, _ := ledger.CategoryMap(d)
	flows := map[string]insights.Flow{}
	for _, f := range insights.CashFlow(txs, cats, "month", plan.LoadSettings(d).Salary()) {
		flows[f.Period] = f
	}
	funded := map[string]money.Cents{}
	rows, err := d.Query(`SELECT month, SUM(amount) FROM goal_moves WHERE kind='funding' GROUP BY month`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m string
		var v money.Cents
		rows.Scan(&m, &v)
		funded[m] = v
	}
	rows.Close()
	cur := now.Format("2006-01")
	month := func(m string) Month {
		f := flows[m]
		x := Month{Month: m, Income: f.Income, Invested: f.Invested, Spending: f.Spending, Funded: funded[m], Complete: m < cur}
		x.LeftOver = f.Income - f.Spending - f.Invested
		x.Available = max(0, x.LeftOver-x.Funded)
		return x
	}
	lines, err := linkFunds(d, gs, now)
	if err != nil {
		return nil, err
	}
	p := &Plan{Goals: gs, Funding: month(ym), Proposal: []Allocation{}, History: []Month{}}
	if p.Pots, err = Pots(d, now); err != nil {
		return nil, err
	}
	var sum money.Cents
	for i := 6; i >= 1; i-- {
		m := month(time.Date(now.Year(), now.Month()-time.Month(i), 1, 0, 0, 0, 0, time.Local).Format("2006-01"))
		p.History = append(p.History, m)
		sum += max(0, m.LeftOver)
	}
	p.AvgLeftOver = sum / 6

	// Suggested split: fill goals in priority order, each up to what it
	// still needs.
	left := p.Funding.Available
	for _, g := range gs {
		if g.Status != "active" || left <= 0 || g.Fund != nil {
			continue
		}
		if a := min(left, g.Remaining); a > 0 {
			p.Proposal = append(p.Proposal, Allocation{GoalID: g.ID, Name: g.Name, Amount: a})
			left -= a
		}
	}
	// ETAs at the average left over, in priority order; and what a target
	// date needs per month.
	var ahead money.Cents
	used := map[int64]money.Cents{} // a line's future contributions taken by goals ahead of this one
	for i := range p.Goals {
		g := &p.Goals[i]
		if g.Status != "active" {
			continue
		}
		if g.Fund != nil {
			lineOutlook(g, lines[g.Fund.LineID], now, used)
			continue
		}
		p.TotalSaved += g.Saved
		p.TotalNeeded += g.Remaining
		ahead += g.Remaining
		switch {
		case g.Target == 0: // no price yet: nothing to fund or forecast
		case g.Remaining == 0:
			g.ETA = cur
		case p.AvgLeftOver > 0:
			months := int((ahead + p.AvgLeftOver - 1) / p.AvgLeftOver)
			g.ETA = time.Date(now.Year(), now.Month()+time.Month(months), 1, 0, 0, 0, 0, time.Local).Format("2006-01")
		}
		if g.TargetDate != "" && g.Remaining > 0 {
			if t, err := time.Parse("2006-01-02", g.TargetDate); err == nil {
				n := (t.Year()-now.Year())*12 + int(t.Month()-now.Month())
				if n < 1 {
					n = 1
				}
				g.PerMonth = (g.Remaining + money.Cents(n) - 1) / money.Cents(n)
				// With the goals ahead of it, its date needs this much left over a month.
				need := (ahead + money.Cents(n) - 1) / money.Cents(n)
				when := t.Format("January 2006")
				switch {
				case p.AvgLeftOver >= need:
					g.Outlook = &Outlook{Tone: "good", Text: fmt.Sprintf("On track for %s", when)}
				case p.AvgLeftOver <= 0:
					g.Outlook = &Outlook{Tone: "bad", Gap: need, Text: fmt.Sprintf("Won't make %s: nothing was left over in the last six months. It needs %s a month left over, with the goals ahead of it.", when, eurS(need))}
				default:
					eta, _ := time.Parse("2006-01", g.ETA)
					g.Outlook = &Outlook{Tone: "warn", Gap: need - p.AvgLeftOver, Text: fmt.Sprintf("Late: funded about %s, not %s. %s a month more left over would make it.", eta.Format("January 2006"), when, eurS(need-p.AvgLeftOver))}
				}
			}
		} else if g.Target > 0 && g.Remaining > 0 && p.AvgLeftOver <= 0 {
			g.Outlook = &Outlook{Tone: "bad", Text: "Nothing was left over in the last six months — at this rate it doesn't get funded."}
		}
	}
	return p, nil
}

// linkFunds works out the goals paid from a budget line's fund: the fund
// held now goes to the line's goals in priority order (then by date), and
// what a goal still needs is its price less what was spent under its tag,
// what was set aside for it and its part of the fund — €3,352 − €380 spent
// − €1,050 in Travel = €1,922. A goal whose line is gone or archived is funded from the left
// over as before. Returns the lines by id, for the outlook.
func linkFunds(d *sql.DB, gs []Goal, now time.Time) (map[int64]plan.Line, error) {
	linkedAny := false
	for _, g := range gs {
		linkedAny = linkedAny || (g.FundingLineID != 0 && g.Status == "active")
	}
	if !linkedAny {
		return nil, nil
	}
	budgets, err := plan.List(d, false)
	if err != nil {
		return nil, err
	}
	txs, err := ledger.All(d, ledger.Filter{})
	if err != nil {
		return nil, err
	}
	r := plan.Compute(budgets, txs, now.Format("2006-01"), now, plan.LoadSettings(d))
	lines := map[int64]plan.Line{}
	for _, l := range r.Lines {
		lines[l.ID] = l
	}
	var linked []*Goal
	for i := range gs {
		g := &gs[i]
		if _, ok := lines[g.FundingLineID]; ok && g.Status == "active" && lines[g.FundingLineID].Kind == "spending" {
			linked = append(linked, g)
		}
	}
	sort.SliceStable(linked, func(i, j int) bool {
		a, b := linked[i], linked[j]
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		return a.TargetDate < b.TargetDate
	})
	// The line's planned one-offs (the Novaturas balance on Travel) are
	// dated commitments: they take the fund first, goals get the rest — so
	// the same money isn't counted for both.
	avail := map[int64]money.Cents{}
	cur := now.Format("2006-01")
	for id, l := range lines {
		if l.FundState != nil {
			avail[id] = max(0, l.FundState.Available-plannedFrom(l.Budget, cur, ""))
		}
	}
	for _, g := range linked {
		l := lines[g.FundingLineID]
		// Money already set aside for it (a month's left over put in before
		// the link) still counts.
		need := max(0, g.Target-g.Spent-g.Saved-g.Planned)
		held := min(avail[l.ID], need)
		avail[l.ID] -= held
		g.Remaining = need - held
		g.Fund = &GoalFund{LineID: l.ID, Line: l.Name, Held: held, Contribution: l.MonthlyShare}
	}
	return lines, nil
}

// lineOutlook judges a linked goal against what its line adds a month up to
// the goal's date (the line's own steps, so a lower amount from April
// counts as lower), not against the month's left over.
//
// Goals on one line share it: in priority order, each takes what it needs
// of the line's additions and the next is judged on what is left, so two
// trips can't both be "on track" against the same €650 a month.
func lineOutlook(g *Goal, l plan.Line, now time.Time, used map[int64]money.Cents) {
	cur := now.Format("2006-01")
	if g.Target == 0 {
		return
	}
	if g.Remaining == 0 {
		g.ETA = cur
		g.Outlook = &Outlook{Tone: "good", Text: fmt.Sprintf("Covered by the %s fund", l.Name)}
		return
	}
	if g.Fund.Contribution > 0 {
		months := int((g.Remaining + g.Fund.Contribution - 1) / g.Fund.Contribution)
		g.ETA = time.Date(now.Year(), now.Month()+time.Month(months), 1, 0, 0, 0, 0, time.Local).Format("2006-01")
	}
	t, err := time.Parse("2006-01-02", g.TargetDate)
	if err != nil {
		return
	}
	n := (t.Year()-now.Year())*12 + int(t.Month()-now.Month())
	if n < 1 {
		n = 1
	}
	var adds money.Cents
	last := ""
	for i := 1; i <= n; i++ {
		m := time.Date(now.Year(), now.Month()+time.Month(i), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
		adds += l.Budget.MonthlyShare(l.Budget.BaseFor(m))
		last = m
	}
	// What the line adds by then, less what its planned one-offs take from
	// it after this month (this month's came off the fund already).
	if last != "" {
		next := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
		adds = max(0, adds-plannedFrom(l.Budget, next, last))
	}
	adds = max(0, adds-used[l.ID])
	used[l.ID] += min(adds, g.Remaining)
	g.PerMonth = (g.Remaining + money.Cents(n) - 1) / money.Cents(n)
	when := t.Format("January 2006")
	if adds >= g.Remaining {
		g.Outlook = &Outlook{Tone: "good", Text: fmt.Sprintf("On track for %s: %s adds %s by then", when, l.Name, eurS(adds))}
		return
	}
	short := g.Remaining - adds
	g.Outlook = &Outlook{Tone: "warn", Gap: (short + money.Cents(n) - 1) / money.Cents(n),
		Text: fmt.Sprintf("%s short by %s: %s adds %s by then", eurS(short), when, l.Name, eurS(adds))}
}

// plannedFrom: the line's planned one-offs still to pay from month from
// (YYYY-MM) to month to ("" = a year on).
func plannedFrom(b plan.Budget, from, to string) money.Cents {
	if to == "" {
		t, _ := time.Parse("2006-01", from)
		to = t.AddDate(0, 11, 0).Format("2006-01")
	}
	var sum money.Cents
	for _, p := range b.PlannedItems {
		if m := p.Month(); p.Status == "planned" && m >= from && m <= to {
			sum += p.Amount
		}
	}
	return sum
}

// Linked returns the goals paid from a budget line's fund, with what they
// hold of it — the forecast takes that money out in the goal's month.
func Linked(d *sql.DB, now time.Time) ([]Goal, error) {
	gs, err := ListAt(d, now)
	if err != nil {
		return nil, err
	}
	if _, err := linkFunds(d, gs, now); err != nil {
		return nil, err
	}
	out := []Goal{}
	for _, g := range gs {
		if g.Fund != nil {
			out = append(out, g)
		}
	}
	return out, nil
}

// Fund records a month's allocations as funding moves, within what that
// month left over and what each goal still needs.
func Fund(d *sql.DB, ym string, allocs []Allocation, now time.Time) (*Plan, error) {
	p, err := Build(d, ym, now)
	if err != nil {
		return nil, err
	}
	if !p.Funding.Complete {
		return nil, errors.New("fund a month once it has ended — its left over isn't known yet")
	}
	need := map[int64]money.Cents{}
	for _, g := range p.Goals {
		if g.Status == "active" {
			need[g.ID] = g.Remaining
		}
	}
	var total money.Cents
	for _, a := range allocs {
		if a.Amount < 0 {
			return nil, errors.New("funding amounts are positive — take money out on the goal itself")
		}
		r, ok := need[a.GoalID]
		if !ok {
			return nil, errors.New("only active goals can be funded")
		}
		if a.Amount > r {
			return nil, errors.New("that is more than the goal still needs")
		}
		need[a.GoalID] -= a.Amount
		total += a.Amount
	}
	if total > p.Funding.Available {
		return nil, errors.New("that is more than the month left over (€" + p.Funding.Available.String() + ")")
	}
	sort.SliceStable(allocs, func(i, j int) bool { return allocs[i].GoalID < allocs[j].GoalID })
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, a := range allocs {
		if a.Amount == 0 {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO goal_moves(goal_id,month,amount,kind,note,created_at) VALUES(?,?,?,'funding','',?)`, a.GoalID, ym, a.Amount, db.Now()); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return Build(d, ym, now)
}

// eurS writes whole euros: €1,234.
func eurS(c money.Cents) string {
	v := (c.Abs() + 50) / 100
	s := fmt.Sprintf("%d", v)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return "€" + s
}

// potKind: accounts money can be set aside in — cash you can reach.
func potKind(k string) bool { return k == "savings" || k == "checking" || k == "cash" }

// heldBy is each goal's money by the account it is set aside in.
func heldBy(d *sql.DB) (map[int64][]Held, error) {
	rows, err := d.Query(`SELECT m.goal_id, m.account_id, COALESCE(a.name, m.account_id), SUM(m.amount)
		FROM goal_moves m LEFT JOIN accounts a ON a.id = m.account_id JOIN goals g ON g.id = m.goal_id
		WHERE m.account_id <> '' AND g.status = 'active' GROUP BY m.goal_id, m.account_id HAVING SUM(m.amount) <> 0 ORDER BY 4 DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]Held{}
	for rows.Next() {
		var id int64
		var h Held
		if err := rows.Scan(&id, &h.AccountID, &h.Name, &h.Amount); err != nil {
			return nil, err
		}
		out[id] = append(out[id], h)
	}
	return out, rows.Err()
}

// Pots are the savings accounts (and any other account money is set aside
// in) with today's balance, what active goals hold there and what is free.
// A goal that is bought or dropped holds nothing any more.
func Pots(d *sql.DB, now time.Time) ([]Pot, error) {
	accts, err := ledger.ListAccounts(d)
	if err != nil {
		return nil, err
	}
	book, err := wealth.LoadBook(d)
	if err != nil {
		return nil, err
	}
	aside, err := setAside(d)
	if err != nil {
		return nil, err
	}
	today := now.Format("2006-01-02")
	out := []Pot{}
	for _, a := range accts {
		if !potKind(a.Kind) || (a.Archived && aside[a.ID] == 0) || (a.Kind != "savings" && aside[a.ID] == 0) {
			continue
		}
		p := Pot{AccountID: a.ID, Name: a.Name, SetAside: aside[a.ID]}
		if pt, ok := book.At(a.ID, today); ok {
			p.Balance = pt.Value
		}
		p.Free = max(0, p.Balance-p.SetAside)
		out = append(out, p)
	}
	return out, nil
}

// setAside: what active goals hold in each account.
func setAside(d *sql.DB) (map[string]money.Cents, error) {
	rows, err := d.Query(`SELECT m.account_id, SUM(m.amount) FROM goal_moves m JOIN goals g ON g.id = m.goal_id
		WHERE m.account_id <> '' AND g.status = 'active' GROUP BY m.account_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]money.Cents{}
	for rows.Next() {
		var id string
		var v money.Cents
		if err := rows.Scan(&id, &v); err != nil {
			return nil, err
		}
		out[id] = v
	}
	return out, rows.Err()
}

// freeIn: an account's balance today not yet set aside for active goals.
func freeIn(d *sql.DB, account string, now time.Time) (money.Cents, error) {
	book, err := wealth.LoadBook(d)
	if err != nil {
		return 0, err
	}
	aside, err := setAside(d)
	if err != nil {
		return 0, err
	}
	var bal money.Cents
	if p, ok := book.At(account, now.Format("2006-01-02")); ok {
		bal = p.Value
	}
	return max(0, bal-aside[account]), nil
}

var moveMu sync.Mutex

// FromDecision puts a purchase from the decision journal on the wish list:
// a goal with its name, price and note, last in priority; the decision
// then follows the goal (see decisions.GoalChanged).
func FromDecision(d *sql.DB, decisionID int64, now time.Time) (Goal, error) {
	x, err := decisions.Get(d, decisionID)
	if err != nil {
		return Goal{}, errors.New("no decision with that id")
	}
	if x.Status != "thinking" {
		return Goal{}, errors.New("only a decision you're still thinking about can go on the wish list")
	}
	g := Goal{Name: x.Title, Target: x.Amount, Note: x.Note}
	if err := Save(d, &g); err != nil {
		return Goal{}, err
	}
	if err := decisions.Linked(d, x.ID, g.ID, now); err != nil {
		d.Exec(`DELETE FROM goals WHERE id=?`, g.ID) // don't leave a goal nothing points to
		return Goal{}, err
	}
	return g, nil
}
