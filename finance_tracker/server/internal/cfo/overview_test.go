package cfo_test

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"ft/internal/cfo"
	"ft/internal/ledger"
	"ft/internal/money"
	"ft/internal/plan"
	. "ft/internal/testutil"
)

func TestBuildOverview(t *testing.T) {
	d := DB(t)
	now := time.Now()
	for i := 0; i < 13; i++ {
		// Step by calendar month: AddDate(0, -i, 0) from the 31st lands back
		// on the 1st of the same month.
		ds := time.Date(now.Year(), now.Month()-time.Month(i), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
		Tx(t, d, ledger.Tx{Date: ds, Amount: E(5000), Category: "salary", AccountID: "swed"})
		for k := 0; k < 5; k++ { // everyday shopping, not one €1,000 one-off
			Tx(t, d, ledger.Tx{Date: ds, Amount: E(200), Category: "food.groceries", AccountID: "swed"})
		}
	}
	Bal(t, d, "swed", now.AddDate(-1, 0, 0).Format("2006-01-02"), 1000)
	Bal(t, d, "swed", now.Format("2006-01-02"), 5000)
	Bal(t, d, "house", "2022-01-01", 300000)
	Bal(t, d, "mortgage", now.AddDate(0, 0, -400).Format("2006-01-02"), -200000)
	b := plan.Budget{Name: "Food", Kind: "spending", Categories: []string{"food"}, Amount: E(500)}
	plan.Save(d, &b, "")
	quiet := plan.Budget{Name: "Gifts", Kind: "spending", Categories: []string{"gifts"}, Amount: E(100)}
	plan.Save(d, &quiet, "")
	o, err := cfo.BuildOverview(d, now, 3)
	if err != nil {
		t.Fatal(err)
	}
	if o.NetWorth != E(5000+300000-200000) || o.Debt != E(200000) || o.InboxOpen != 3 {
		t.Fatalf("%+v", o)
	}
	if o.NetWorth12m != E(4000) {
		t.Errorf("12-month change %v", o.NetWorth12m)
	}
	// Liquid view: only cash moved, so its change matches; the house is out.
	if o.Liquid != E(5000) || o.Liquid12m != E(4000) || o.Spark[len(o.Spark)-1].Liquid != E(5000) {
		t.Errorf("liquid %v / 12m %v / spark %+v", o.Liquid, o.Liquid12m, o.Spark[len(o.Spark)-1])
	}
	if o.Avg12.Income != E(5000) || o.Avg12.Spending != E(1000) || o.Avg12.SavingsRate != 0.8 {
		t.Errorf("trailing average %+v", o.Avg12)
	}
	if o.Month.Spending != E(1000) || len(o.Plan.Over) != 1 || o.Plan.Over[0].Name != "Food" {
		t.Errorf("month + plan pulse %+v %+v", o.Month, o.Plan)
	}
	// Busiest budgets first: Food (200% used) before Gifts (0%).
	if len(o.Plan.Lines) != 2 || o.Plan.Lines[0].Name != "Food" || o.Plan.Lines[1].Name != "Gifts" {
		t.Errorf("plan lines %+v", o.Plan.Lines)
	}
	// The breakdown adds up to left-to-spend, and the unpaid obligation is due
	// on the day it was paid last month (unless that day has passed).
	// An obligation paid on the 28th last month, not yet this month.
	alimony := plan.Budget{Name: "Alimony", Kind: "fixed", Categories: []string{"kids.alimony"}, Amount: E(300)}
	plan.Save(d, &alimony, "")
	prev := time.Date(now.Year(), now.Month()-1, 28, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	Tx(t, d, ledger.Tx{Date: prev, Amount: E(300), Category: "kids.alimony", AccountID: "swed"})
	o, _ = cfo.BuildOverview(d, now, 3)
	p := o.Plan
	if p.IncomeBase-p.FixedPlanned-p.SavingPlanned-p.FundSetAside-p.FreeSpent != p.SafeToSpend || p.FixedPlanned != E(300) {
		t.Errorf("breakdown %+v", p)
	}
	wantDue := ""
	if now.Day() <= 28 {
		wantDue = time.Date(now.Year(), now.Month(), 28, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	}
	if len(p.Fixed) != 1 || p.Fixed[0].Name != "Alimony" || p.Fixed[0].Spent != 0 || p.Fixed[0].Due != wantDue {
		t.Errorf("fixed %+v, want due %q", p.Fixed, wantDue)
	}
	// The month timeline: every day of the month, actuals only up to today,
	// adding up to "spent so far"; the due obligation is an event.
	dim := time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	var daySum money.Cents
	for _, d := range p.Days {
		daySum += d.Spent
		if (d.Cum != nil) != (d.Day <= now.Day()) {
			t.Errorf("day %d cum %v", d.Day, d.Cum)
		}
	}
	if len(p.Days) != dim || daySum != p.FreeSpent || p.Days[dim-1].Typical <= 0 {
		t.Errorf("timeline %d days, sum %v vs free %v, typical %v", len(p.Days), daySum, p.FreeSpent, p.Days[dim-1].Typical)
	}
	found := wantDue == ""
	for _, e := range p.Events {
		if e.Kind == "fixed" && e.Label == "Alimony" && !e.Done && e.Day == 28 {
			found = true
		}
	}
	if !found {
		t.Errorf("events %+v", p.Events)
	}
	if len(o.Spark) < 24 || len(o.Recent) == 0 || o.Emergency.Months <= 0 {
		t.Errorf("spark %d recent %d emergency %+v", len(o.Spark), len(o.Recent), o.Emergency)
	}
	if len(o.Stale) != 1 { // the mortgage value is 400 days old
		t.Errorf("stale %+v", o.Stale)
	}
}

// Home tests the plan against how recent months really ended: six complete
// months of day-to-day spending above what the plan leaves all end over. A
// fund that paid more than it held is named, with what it held.
func TestTrackRecordAndFundsOver(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	for _, m := range []string{"2026-03", "2026-04", "2026-05", "2026-06", "2026-07", "2026-08", "2026-09"} {
		Tx(t, d, ledger.Tx{Date: m + "-10", Amount: E(3000), Category: "salary", AccountID: "swed"})
		Tx(t, d, ledger.Tx{Date: m + "-12", Amount: E(3500), Category: "food.groceries", AccountID: "swed"})
	}
	Tx(t, d, ledger.Tx{Date: "2026-10-10", Amount: E(3000), Category: "salary", AccountID: "swed"})
	Tx(t, d, ledger.Tx{Date: "2026-10-05", Amount: E(300), Category: "transport.car", AccountID: "swed"})
	transport := plan.Budget{Name: "Transport", Kind: "spending", Categories: []string{"transport"}, Amount: E(50), Fund: true, StartMonth: "2026-10"}
	if err := plan.Save(d, &transport, ""); err != nil {
		t.Fatal(err)
	}
	o, err := cfo.BuildOverview(d, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := o.Plan
	if len(p.Track) != 6 || p.Track[0].Month != "2026-04" || p.Track[5].Month != "2026-09" {
		t.Fatalf("track %+v", p.Track)
	}
	for _, m := range p.Track {
		if m.Left != E(-500) || m.Spent != E(3500) {
			t.Errorf("%s: left %v spent %v", m.Month, m.Left, m.Spent)
		}
	}
	// A usual month: each of these spent €500 more than came in.
	if o.UsualSaved != E(-500) || o.UsualRate > -0.16 || o.UsualRate < -0.17 {
		t.Errorf("usual month %v / %.3f", o.UsualSaved, o.UsualRate)
	}
	if p.FreePlanned != E(2950) {
		t.Errorf("free planned %v", p.FreePlanned)
	}
	if len(p.FundsOver) != 1 || p.FundsOver[0].Name != "Transport" || p.FundsOver[0].Budgeted != E(50) || p.FundsOver[0].Remaining != E(-250) {
		t.Errorf("funds over %+v", p.FundsOver)
	}
	if p.Days[len(p.Days)-1].Proj == nil || p.ExpectedRest <= 0 || p.ProjectedLeft != p.SafeToSpend-p.ExpectedRest {
		t.Errorf("forecast rest %v left %v", p.ExpectedRest, p.ProjectedLeft)
	}
}

// Spending still waiting in the bank inbox counts on the day it happened —
// the line and left to spend move when you spend, not when you review. Rows
// flagged as duplicates or own-account moves, and obligations the plan
// already counts in full, are left out.
func TestUnreviewedSpendingCountsToday(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	for _, m := range []string{"2026-07", "2026-08", "2026-09", "2026-10"} {
		Tx(t, d, ledger.Tx{Date: m + "-10", Amount: E(3000), Category: "salary", AccountID: "swed"})
	}
	Tx(t, d, ledger.Tx{Date: "2026-10-05", Amount: E(100), Category: "food.groceries", AccountID: "swed"})
	alimony := plan.Budget{Name: "Alimony", Kind: "fixed", Categories: []string{"kids.alimony"}, Amount: E(500)}
	if err := plan.Save(d, &alimony, ""); err != nil {
		t.Fatal(err)
	}
	before, err := cfo.BuildOverview(d, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range []struct {
		date, kind, cat, verdict, state string
		amount                          float64
	}{
		{"2026-10-15", "expense", "food.restaurants", "new", "open", 40},     // counts
		{"2026-10-16", "expense", "", "needs_review", "open", 12.5},          // counts, no category yet
		{"2026-10-16", "expense", "food.groceries", "duplicate", "open", 99}, // already in the ledger
		{"2026-10-16", "expense", "kids.alimony", "new", "open", 500},        // the obligation is planned in full
		{"2026-10-14", "expense", "food.groceries", "new", "imported", 77},   // already imported
		{"2026-09-30", "expense", "food.groceries", "new", "open", 66},       // last month
		{"2026-10-16", "transfer", "transfer.internal", "internal", "open", 1000},
	} {
		if _, err := d.Exec(`INSERT INTO bank_inbox(external_id,date,kind,amount,category,verdict,state,first_seen_at,last_seen_at) VALUES(?,?,?,?,?,?,?,?,?)`,
			fmt.Sprint("x", i), r.date, r.kind, E(r.amount), r.cat, r.verdict, r.state, "2026-10-16T00:00:00Z", "2026-10-16T00:00:00Z"); err != nil {
			t.Fatal(err)
		}
	}
	o, err := cfo.BuildOverview(d, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := o.Plan
	if p.Unreviewed != E(52.5) || p.UnreviewedCount != 2 {
		t.Fatalf("unreviewed %v ×%d", p.Unreviewed, p.UnreviewedCount)
	}
	if p.SafeToSpend != before.Plan.SafeToSpend-E(52.5) || p.FreeSpent != before.Plan.FreeSpent+E(52.5) {
		t.Errorf("safe %v (was %v), free %v (was %v)", p.SafeToSpend, before.Plan.SafeToSpend, p.FreeSpent, before.Plan.FreeSpent)
	}
	if p.Days[14].Spent != E(40) || p.Days[15].Spent != E(12.5) || *p.Days[15].Cum != E(152.5) {
		t.Errorf("days 15–16: %v %v cum %v", p.Days[14].Spent, p.Days[15].Spent, *p.Days[15].Cum)
	} // Plan shows the same left-to-spend as Home.
	if r, err := cfo.BudgetReport(d, "2026-10", now); err != nil || r.SafeToSpend != p.SafeToSpend || r.Unreviewed != E(52.5) {
		t.Errorf("plan %v / unreviewed %v vs home %v", r.SafeToSpend, r.Unreviewed, p.SafeToSpend)
	}
}

// The year so far carries mortgage principal and refunds like each month
// does (it used to report €0 principal to the assistants all year).
func TestOverviewYearPrincipal(t *testing.T) {
	d := DB(t)
	now := time.Now()
	ds := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	Tx(t, d, ledger.Tx{Date: ds, Kind: "transfer", Amount: E(450), Category: "transfer.debt", AccountID: "swed", ToAccountID: "mortgage"})
	Tx(t, d, ledger.Tx{Date: ds, Amount: E(30), Category: "refunds", AccountID: "swed"})
	o, err := cfo.BuildOverview(d, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	if o.Year.Principal != E(450) || o.Year.Refunds != E(30) || o.Year.Invested != E(450) {
		t.Errorf("year %+v", o.Year)
	}
}

// Home's free budget is the plan's spending lines for the month, with the
// loan (fixed) and the ETF (saving) left out, and wants told apart by the
// seeded category flags: food is essential, leisure and shopping are not.
func TestOverviewFreeBudgetShowsSpendingLinesWithWantsApart(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	for _, b := range []plan.Budget{
		{Name: "Loan", Kind: "fixed", Categories: []string{"housing.mortgage"}, Amount: E(700)},
		{Name: "ETF", Kind: "saving", Categories: []string{"transfer.invest"}, Amount: E(500)},
		{Name: "Food", Kind: "spending", Categories: []string{"food"}, Amount: E(400)},
		{Name: "Leisure & shopping", Kind: "spending", Categories: []string{"leisure", "shopping"}, Amount: E(200)},
	} {
		if err := plan.Save(d, &b, ""); err != nil {
			t.Fatal(err)
		}
	}
	Tx(t, d, ledger.Tx{Date: "2026-11-02", Amount: E(4000), Category: "salary", AccountID: "swed"})
	Tx(t, d, ledger.Tx{Date: "2026-11-03", Amount: E(700), Category: "housing.mortgage", AccountID: "swed"})
	Tx(t, d, ledger.Tx{Date: "2026-11-05", Amount: E(150), Category: "food.groceries", AccountID: "swed"})
	Tx(t, d, ledger.Tx{Date: "2026-11-09", Amount: E(60), Category: "leisure.events", AccountID: "swed"})
	o, err := cfo.BuildOverview(d, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	f := o.Plan.Free
	if f.Budgeted != E(600) || f.Spent != E(210) || f.Left != E(390) {
		t.Fatalf("free budget %v / %v / %v", f.Budgeted, f.Spent, f.Left)
	}
	if f.Wants.Budgeted != E(200) || f.Wants.Spent != E(60) || len(f.Wants.Lines) != 1 || f.Wants.Lines[0] != "Leisure & shopping" {
		t.Fatalf("wants %+v", f.Wants)
	}
	if f.Needs.Budgeted != E(400) || f.Needs.Spent != E(150) {
		t.Fatalf("needs %+v", f.Needs)
	}
	// The same month from the salary: €4,000 − €700 − €500 = €2,800 free;
	// groceries essential, the concert optional; the rest left to spend.
	m := o.Plan.FreeMoney
	if m == nil || m.Free != E(2800) || m.Essential != E(150) || m.Optional != E(60) || m.LeftToSpend != o.Plan.SafeToSpend {
		t.Fatalf("free money %+v (left to spend %v)", m, o.Plan.SafeToSpend)
	}
}

// Plan shows the spending budget for any month it is turned to, not only
// the current one: each month's report carries its own needs and wants.
func TestEveryMonthsPlanReportCarriesItsSpendingBudget(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	for _, b := range []plan.Budget{
		{Name: "Food", Kind: "spending", Categories: []string{"food"}, Amount: E(400)},
		{Name: "Leisure", Kind: "spending", Categories: []string{"leisure"}, Amount: E(200)},
	} {
		if err := plan.Save(d, &b, ""); err != nil {
			t.Fatal(err)
		}
	}
	Tx(t, d, ledger.Tx{Date: "2026-09-20", Amount: E(90), Category: "leisure.events", AccountID: "swed"})
	Tx(t, d, ledger.Tx{Date: "2026-11-05", Amount: E(30), Category: "food.groceries", AccountID: "swed"})
	r, err := cfo.BudgetReport(d, "2026-09", now)
	if err != nil {
		t.Fatal(err)
	}
	if r.Free == nil || r.Free.Spent != E(90) || r.Free.Wants.Spent != E(90) || r.Free.Needs.Spent != 0 || r.Free.Budgeted != E(600) {
		t.Fatalf("September's spending budget %+v", r.Free)
	}
}

// Mid-month, with pay in and the fixed bills not yet out, the month-to-date
// savings rate is high by construction (81.7% on 12 Dec 2026). The
// projected rate counts the €2,000 of fixed bills still to come and the
// usual rest of the month, and lands well below it.
func TestProjectedSavingsRateCountsWhatIsStillToCome(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	for _, m := range []string{"2026-07", "2026-08", "2026-09", "2026-10"} {
		Tx(t, d, ledger.Tx{Date: m + "-10", Amount: E(5000), Category: "salary", AccountID: "swed"})
		if m != "2026-10" {
			Tx(t, d, ledger.Tx{Date: m + "-17", Amount: E(2000), Category: "kids.alimony", AccountID: "swed"})
			Tx(t, d, ledger.Tx{Date: m + "-20", Amount: E(900), Category: "food.groceries", AccountID: "swed"})
		}
	}
	Tx(t, d, ledger.Tx{Date: "2026-10-05", Amount: E(400), Category: "food.groceries", AccountID: "swed"})
	fixed := plan.Budget{Name: "Alimony", Kind: "fixed", Categories: []string{"kids.alimony"}, Amount: E(2000)}
	if err := plan.Save(d, &fixed, ""); err != nil {
		t.Fatal(err)
	}
	o, err := cfo.BuildOverview(d, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	r := o.Month.ProjectedSavingsRate
	// Month to date: (5000 − 400) / 5000 = 92%. At month end the €2,000
	// and the rest of the month's usual spending are gone too.
	if r == nil || o.Month.SavingsRate < 0.9 {
		t.Fatalf("month to date %v, projected %v", o.Month.SavingsRate, r)
	}
	want := (E(5000) - E(400) - E(2000) - o.Plan.ExpectedRest).Float() / 5000
	if *r > 0.52 || math.Abs(*r-want) > 0.001 || o.Plan.ExpectedRest <= 0 {
		t.Errorf("projected %v, want %.3f (rest of month %v)", *r, want, o.Plan.ExpectedRest)
	}
	// The month review judges the month by it, not by the 92% so far.
	mr, err := cfo.BuildMonthReview(d, "2026-10", now)
	if err != nil {
		t.Fatal(err)
	}
	if mr.Flow.ProjectedSavingsRate == nil || *mr.Flow.ProjectedSavingsRate != *r || !strings.HasPrefix(mr.Verdict, "Heading for about") || mr.Tone != "neutral" {
		t.Errorf("review %q (%s), projected %v", mr.Verdict, mr.Tone, mr.Flow.ProjectedSavingsRate)
	}
	// A month heading past its income says by how much, in euros.
	Tx(t, d, ledger.Tx{Date: "2026-10-11", Amount: E(4000), Category: "leisure", AccountID: "swed"})
	o, _ = cfo.BuildOverview(d, now, 0)
	mr, _ = cfo.BuildMonthReview(d, "2026-10", now)
	if o.Month.ProjectedSaved >= 0 || !strings.Contains(mr.Verdict, eurText(-o.Month.ProjectedSaved)+" more spent than earned") {
		t.Errorf("over: kept %v, review %q", o.Month.ProjectedSaved, mr.Verdict)
	}
}

// The plan beyond its income reaches the overview with what weighs in it.
func TestOverviewSaysWhenThePlanExceedsIncome(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	plan.SaveSettings(d, plan.Settings{IncomeMode: "manual", ManualIncome: E(1000), WithdrawalRate: 4, ExpectedReturn: 5, EmergencyMonths: 3})
	fixed := plan.Budget{Name: "Rent", Kind: "fixed", Categories: []string{"housing.rent"}, Amount: E(900)}
	travel := plan.Budget{Name: "Travel", Kind: "spending", Categories: []string{"travel"}, Amount: E(300), Fund: true, StartMonth: "2026-09"}
	food := plan.Budget{Name: "Food", Kind: "spending", Categories: []string{"food"}, Amount: E(50)}
	for _, b := range []*plan.Budget{&fixed, &travel, &food} {
		if err := plan.Save(d, b, ""); err != nil {
			t.Fatal(err)
		}
	}
	o, err := cfo.BuildOverview(d, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	if o.Plan.OverIncome != E(250) || len(o.Plan.OverItems) != 1 || o.Plan.OverItems[0].Name != "Travel" || o.Plan.OverItems[0].Kind != "fund" {
		t.Errorf("over %v items %+v", o.Plan.OverIncome, o.Plan.OverItems)
	}
	// The lines (not the fund) still show Food's €50 left; nothing of it is free.
	if o.Plan.LinesLeft != E(50) || o.Plan.SafeToSpend > 0 {
		t.Errorf("lines left %v, safe %v", o.Plan.LinesLeft, o.Plan.SafeToSpend)
	}
}

// eurText formats as the verdicts do: whole euros with thousands commas.
func eurText(c money.Cents) string {
	s := fmt.Sprint(int64(math.Round(c.Float())))
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return "€" + s
}
