package cfo_test

import (
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"ft/internal/cfo"
	"ft/internal/goals"
	"ft/internal/ledger"
	"ft/internal/money"
	"ft/internal/plan"
	. "ft/internal/testutil"
	"ft/internal/wealth"
)

// planLine saves a line at its first amount, then each step from its month.
func planLine(t *testing.T, d *sql.DB, b plan.Budget, steps ...plan.Step) plan.Budget {
	t.Helper()
	if err := plan.Save(d, &b, ""); err != nil {
		t.Fatal(err)
	}
	for _, s := range steps {
		b.Amount = s.Amount
		if err := plan.Save(d, &b, s.FromMonth); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

func setLoan(t *testing.T, d *sql.DB, details string) {
	t.Helper()
	a, err := ledger.GetAccount(d, "mortgage")
	if err != nil {
		t.Fatal(err)
	}
	a.Details = json.RawMessage(details)
	if _, err := ledger.SaveAccount(d, a); err != nil {
		t.Fatal(err)
	}
}

func month(t *testing.T, f *cfo.Forecast, m string) cfo.ForecastMonth {
	t.Helper()
	for _, x := range f.Months {
		if x.Month == m {
			return x
		}
	}
	t.Fatalf("no %s in the forecast", m)
	return cfo.ForecastMonth{}
}

func lineIn(fm cfo.ForecastMonth, name string) cfo.ForecastLine {
	for _, l := range fm.Lines {
		if l.Name == name {
			return l
		}
	}
	return cfo.ForecastLine{}
}

// The spec's example: €260,628 owed when 6M EURIBOR resets to 3.07% (+1.30%
// margin), repaid over the 305 months to July 2052, is €1,416.58 a month
// from March.
func TestLoanPaymentIsRepricedFromTheMonthAfterItsReset(t *testing.T) {
	v := wealth.LoanView{Balance: E(260628), BalanceDate: "2027-02-17", Rate: 3.95, MonthsLeft: 306,
		Details: ledger.LoanDetails{BaseRate: 2.65, Margin: 1.3, MonthlyPayment: 1361.66, PaymentDay: 17, RateResetDate: "2027-02-17", EndDate: "2052-07-17"}}
	from, pay, ok := wealth.PaymentAfterReset(v, 3.07)
	if !ok || from != "2027-03" || pay != E(1416.58) {
		t.Fatalf("from %s pay %v ok %v", from, pay, ok)
	}
	// Payments up to the reset run at today's rate first: from November's
	// balance, December, January and the 17 February payment come off
	// before the new rate, leaving about €260,124 and €1,413.7 a month.
	v.Balance, v.BalanceDate = E(261630.22), "2026-11-18"
	_, pay2, _ := wealth.PaymentAfterReset(v, 3.07)
	if pay2 >= E(1416) || pay2 < E(1411) {
		t.Errorf("rolled forward to %v", pay2)
	}
	if _, _, ok := wealth.PaymentAfterReset(wealth.LoanView{Balance: E(1000), BalanceDate: "2026-11-18"}, 3); ok {
		t.Error("a loan with no reset date has nothing to re-price")
	}
}

// The plan forecast takes each month from the budget lines and their steps
// (tests 8–10 and 11 of the spec): the alimony step in January, the
// mortgage re-priced from March, the ETF at €1,340 from June next to the
// pension, income tax in April before the 1 May deadline, and a goal
// linked to the Travel line not added on top of it. History mode stays as
// it was.
func TestPlanForecastFollowsTheBudgetLines(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	st := plan.LoadSettings(d)
	st.IncomeMode, st.GrossSalary = "gross", E(8400)
	if err := plan.SaveSettings(d, st); err != nil {
		t.Fatal(err)
	}
	setLoan(t, d, `{"asset_id":"house","base_rate":2.65,"margin":1.3,"monthly_payment":1361.66,"payment_day":17,"rate_reset_date":"2027-02-17","end_date":"2052-07-17","forecast_base_rate":3.07}`)
	Bal(t, d, "mortgage", "2026-11-18", -261630.22)
	Bal(t, d, "swed", "2026-12-05", 6000)
	planLine(t, d, plan.Budget{Name: "Loan payments", Kind: "fixed", Categories: []string{"housing.mortgage_interest", "transfer.debt"}, Amount: E(1361.66)})
	planLine(t, d, plan.Budget{Name: "Alimony", Kind: "fixed", Categories: []string{"kids.alimony"}, Amount: E(1000)}, plan.Step{FromMonth: "2027-01", Amount: E(1067)})
	planLine(t, d, plan.Budget{Name: "ETF", Kind: "saving", Categories: []string{"transfer.invest"}, Amount: E(1000)}, plan.Step{FromMonth: "2027-06", Amount: E(1340)})
	planLine(t, d, plan.Budget{Name: "Artea", Kind: "saving", Categories: []string{"transfer.pension"}, Amount: E(200)})
	travel := planLine(t, d, plan.Budget{Name: "Travel", Kind: "spending", Categories: []string{"travel"}, Fund: true, StartMonth: "2026-11", Amount: E(400)}, plan.Step{FromMonth: "2026-12", Amount: E(650)})
	Tx(t, d, ledger.Tx{Date: "2026-06-30", Amount: E(600), Category: "investment_income", AccountID: "swed"})
	// Ski clothes for the trip: under its tag, not in Travel's category.
	Tx(t, d, ledger.Tx{Date: "2026-11-20", Amount: E(380), Category: "shopping.clothing", Tags: []string{"trip:italy-ski-2027"}, AccountID: "swed"})
	ski := goals.Goal{Name: "Italy skiing", Target: E(3352), TargetDate: "2027-03-06", Tag: "trip:italy-ski-2027", Status: "active", FundingLineID: travel.ID}
	if err := goals.Save(d, &ski); err != nil {
		t.Fatal(err)
	}

	c, err := cfo.CompareForecast(d, now, 12, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	f := c.Baseline
	if f.Mode != "plan" || len(f.Months) != 12 {
		t.Fatalf("mode %s, %d months", f.Mode, len(f.Months))
	}
	_, newPay, ok := wealth.PaymentAfterReset(wealth.Loans(mustBook(t, d), nil, now)[0], 3.07)
	if !ok {
		t.Fatal("no re-priced payment")
	}
	if jan := month(t, f, "2027-01"); jan.Fixed != E(1361.66+1067) {
		t.Errorf("january fixed %v", jan.Fixed)
	}
	for _, m := range []string{"2027-03", "2027-04", "2027-05"} {
		if fm := month(t, f, m); fm.Fixed != newPay+E(1067) || lineIn(fm, "Loan payments").Source != "loan reset" {
			t.Errorf("%s fixed %v, want %v + 1067 (%+v)", m, fm.Fixed, newPay, lineIn(fm, "Loan payments"))
		}
	}
	if may, jun := month(t, f, "2027-05"), month(t, f, "2027-06"); may.Saving != E(1200) || jun.Saving != E(1540) || lineIn(jun, "ETF").Source != "step from 2027-06" {
		t.Errorf("saving may %v june %v (%+v)", may.Saving, jun.Saving, lineIn(jun, "ETF"))
	}
	hasTax := func(fm cfo.ForecastMonth) bool {
		for _, it := range fm.Dated {
			if it.Kind == "tax" {
				return true
			}
		}
		return false
	}
	if !hasTax(month(t, f, "2027-04")) || hasTax(month(t, f, "2027-05")) {
		t.Errorf("income tax not in April: apr %+v may %+v", month(t, f, "2027-04").Dated, month(t, f, "2027-05").Dated)
	}
	for _, m := range f.Months {
		for _, it := range m.Dated {
			if it.Kind == "goal" {
				t.Errorf("linked goal added in %s: %+v", m.Month, it)
			}
		}
	}
	// Every month adds up.
	for _, m := range f.Months {
		net := m.Income - m.Fixed - m.Saving - m.Spending - m.Other
		for _, it := range m.Dated {
			net -= it.Amount
		}
		if net != m.Net {
			t.Errorf("%s net %v, parts give %v", m.Month, m.Net, net)
		}
	}

	// The goal counts the fund: €3,352 − €380 spent − €1,050 in Travel.
	gp, err := goals.Build(d, "", now)
	if err != nil {
		t.Fatal(err)
	}
	g := gp.Goals[0]
	if g.Remaining != E(1922) || g.Fund == nil || g.Fund.Held != E(1050) || g.Fund.Line != "Travel" || g.Outlook == nil || g.Outlook.Tone != "good" {
		t.Errorf("linked goal %+v fund %+v outlook %+v", g, g.Fund, g.Outlook)
	}
	for _, a := range gp.Proposal {
		if a.GoalID == ski.ID {
			t.Error("a goal funded by its line takes nothing from the left over")
		}
	}

	// History mode keeps the goal and May for the tax, as before.
	h, err := cfo.CompareForecast(d, now, 12, cfo.ModeHistory, nil)
	if err != nil {
		t.Fatal(err)
	}
	if h.Baseline.Mode != "history" || !hasTax(month(t, h.Baseline, "2027-05")) {
		t.Errorf("history mode changed: %+v", month(t, h.Baseline, "2027-05").Dated)
	}
	found := false
	for _, it := range month(t, h.Baseline, "2027-03").Dated {
		found = found || it.Kind == "goal"
	}
	if !found {
		t.Error("history mode lost the goal")
	}
	both, err := cfo.CompareForecast(d, now, 12, cfo.ModeBoth, nil)
	if err != nil || both.History == nil || both.Baseline.Mode != "plan" {
		t.Fatalf("both: %v %+v", err, both)
	}
	if _, err := cfo.CompareForecast(d, now, 12, "guess", nil); err == nil {
		t.Error("an unknown mode is an error")
	}
}

// A step the owner put on the loan line from the reset month on is their
// own pricing of the reset: it wins over the computed payment.
func TestALoanStepOverridesTheComputedReset(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	setLoan(t, d, `{"base_rate":2.65,"margin":1.3,"monthly_payment":1361.66,"payment_day":17,"rate_reset_date":"2027-02-17","end_date":"2052-07-17","forecast_base_rate":3.07}`)
	Bal(t, d, "mortgage", "2026-11-18", -261630.22)
	planLine(t, d, plan.Budget{Name: "Loan payments", Kind: "fixed", Categories: []string{"transfer.debt"}, Amount: E(1361.66)}, plan.Step{FromMonth: "2027-03", Amount: E(1500)})
	f, err := cfo.PlanForecast(d, now, 6, nil, cfo.PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if mar := month(t, f, "2027-03"); mar.Fixed != E(1500) || lineIn(mar, "Loan payments").Source != "step from 2027-03" {
		t.Errorf("march %v %+v", mar.Fixed, lineIn(mar, "Loan payments"))
	}
}

// A non-fund line is forecast at what it really uses of its limit (kept to
// 0.6–1.0); a fund line at its full amount; spending no line covers at its
// median month, without a one-off above the category's 90th percentile.
func TestPlanForecastUsesUsageAndTheMedianOfUncoveredSpending(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	planLine(t, d, plan.Budget{Name: "Health", Kind: "spending", Categories: []string{"health"}, Amount: E(100)})
	planLine(t, d, plan.Budget{Name: "Subscriptions", Kind: "spending", Categories: []string{"subscriptions"}, Amount: E(60)})
	planLine(t, d, plan.Budget{Name: "Gifts", Kind: "spending", Categories: []string{"gifts"}, Fund: true, StartMonth: "2026-06", Amount: E(80)})
	for _, m := range []string{"2026-06", "2026-07", "2026-08", "2026-09", "2026-10", "2026-11"} {
		Tx(t, d, ledger.Tx{Date: m + "-03", Amount: E(20), Category: "health", AccountID: "swed"})        // 20% of 100 → 0.6
		Tx(t, d, ledger.Tx{Date: m + "-04", Amount: E(48), Category: "subscriptions", AccountID: "swed"}) // 80%
		Tx(t, d, ledger.Tx{Date: m + "-05", Amount: E(10), Category: "gifts", AccountID: "swed"})
		Tx(t, d, ledger.Tx{Date: m + "-06", Amount: E(30), Category: "other", AccountID: "swed"})
	}
	Tx(t, d, ledger.Tx{Date: "2026-09-10", Amount: E(900), Category: "other", AccountID: "swed"}) // a vet bill: left out
	f, err := cfo.PlanForecast(d, now, 3, nil, cfo.PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	jan := month(t, f, "2027-01")
	if h := lineIn(jan, "Health"); h.Amount != E(60) || h.Source != "line × 0.60 usage" {
		t.Errorf("health %+v", h)
	}
	if s := lineIn(jan, "Subscriptions"); s.Amount != E(48) {
		t.Errorf("subscriptions %+v", s)
	}
	if g := lineIn(jan, "Gifts"); g.Amount != E(80) {
		t.Errorf("a fund line is taken in full: %+v", g)
	}
	// Six months of €30 and six with nothing: the median month is €15.
	var p cfo.ForecastLine
	for _, x := range jan.Lines {
		if x.Kind == "other" {
			p = x
		}
	}
	if p.Amount != E(15) || jan.Other != E(15) || p.Name == "other" || p.Name == "" {
		t.Errorf("other %+v other %v", p, jan.Other)
	}
	if jan.Spending != E(60+48+80) {
		t.Errorf("spending %v", jan.Spending)
	}
	full, _ := cfo.PlanForecast(d, now, 3, nil, cfo.PlanOptions{NoUsage: true})
	if h := lineIn(month(t, full, "2027-01"), "Health"); h.Amount != E(100) {
		t.Errorf("usage off: %+v", h)
	}
	// Plan beside history: Health plans €60 a month, spent €10 on average
	// over the last 12 months (six months of €20).
	var health *cfo.LineCompare
	for i := range f.Compare {
		if f.Compare[i].Name == "Health" {
			health = &f.Compare[i]
		}
	}
	if health == nil || health.Plan != E(60) || health.History != E(10) || health.Diff != E(50) {
		t.Errorf("compare %+v", f.Compare)
	}
	// This month: what is left of each line after what was spent so far.
	Tx(t, d, ledger.Tx{Date: "2026-12-02", Amount: E(45), Category: "health", AccountID: "swed"})
	f2, _ := cfo.PlanForecast(d, now, 3, nil, cfo.PlanOptions{})
	if h := lineIn(f2.Months[0], "Health"); h.Amount != E(15) {
		t.Errorf("december health left %+v", h)
	}
}

func TestUsageFactorStaysWithinItsBounds(t *testing.T) {
	cells := func(spent ...float64) []plan.MonthCell {
		var out []plan.MonthCell
		for i, s := range spent {
			out = append(out, plan.MonthCell{Month: time.Date(2026, time.Month(i+1), 1, 0, 0, 0, 0, time.UTC).Format("2006-01"), Budget: E(100), Spent: money.FromFloat(s)})
		}
		return out
	}
	for _, c := range []struct {
		name  string
		cells []plan.MonthCell
		want  float64
	}{
		{"nothing spent → 0.6", cells(0, 0, 0), 0.6},
		{"overspent → 1.0", cells(150, 200, 120), 1.0},
		{"85% used", cells(80, 90, 85), 0.85},
		{"no history → 1.0", nil, 1.0},
		{"only the last six months count", cells(500, 500, 50, 50, 50, 50, 50, 50), 0.6},
	} {
		if got := cfo.UsageFactor(c.cells, "2027-01"); got < c.want-1e-9 || got > c.want+1e-9 {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func mustBook(t *testing.T, d *sql.DB) *wealth.Book {
	t.Helper()
	b, err := wealth.LoadBook(d)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A reset on the 1st re-prices that month's payment on the 17th; with no
// end date the months left come from the schedule.
func TestLoanResetTimingAndNoEndDate(t *testing.T) {
	v := wealth.LoanView{Balance: E(100000), BalanceDate: "2027-02-28", Rate: 4, MonthsLeft: 120,
		Details: ledger.LoanDetails{Margin: 1.3, MonthlyPayment: 1012.45, PaymentDay: 17, RateResetDate: "2027-03-01"}}
	from, pay, ok := wealth.PaymentAfterReset(v, 2.7)
	if !ok || from != "2027-03" {
		t.Fatalf("from %s ok %v", from, ok)
	}
	// No payment between the balance and the reset: 120 months at 4%.
	if want := money.FromFloat(wealth.Annuity(100000, 4, 120)); pay != want {
		t.Errorf("pay %v want %v", pay, want)
	}
}

// What-ifs in plan mode change the totals and the lines together, so a
// month's breakdown still adds up; leaner months from a month on, a saving
// amount, a purchase.
func TestPlanForecastScenarioKeepsTheBreakdownWhole(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	st := plan.LoadSettings(d)
	st.IncomeMode, st.ManualIncome = "manual", E(5000)
	plan.SaveSettings(d, st)
	Bal(t, d, "swed", "2026-12-05", 4000)
	planLine(t, d, plan.Budget{Name: "Food", Kind: "spending", Categories: []string{"food"}, Amount: E(500)})
	planLine(t, d, plan.Budget{Name: "ETF", Kind: "saving", Categories: []string{"transfer.invest"}, Amount: E(1000)})
	planLine(t, d, plan.Budget{Name: "Alimony", Kind: "fixed", Categories: []string{"kids.alimony"}, Amount: E(1000)})
	for _, m := range []string{"2026-06", "2026-07", "2026-08", "2026-09", "2026-10", "2026-11"} {
		Tx(t, d, ledger.Tx{Date: m + "-03", Amount: E(500), Category: "food.groceries", AccountID: "swed"})
		Tx(t, d, ledger.Tx{Date: m + "-04", Amount: E(40), Category: "other", AccountID: "swed"})
	}
	Tx(t, d, ledger.Tx{Date: "2026-12-02", Amount: E(1000), Category: "kids.alimony", AccountID: "swed"})
	saving := 600.0
	sc := &cfo.Scenario{EverydayPct: -10, From: "2027-02", Saving: &saving, Purchases: []cfo.ForecastItem{{Label: "Bike", Month: "2027-03", Amount: E(900)}}}
	c, err := cfo.CompareForecast(d, now, 6, cfo.ModePlan, sc)
	if err != nil {
		t.Fatal(err)
	}
	base, alt := c.Baseline, c.Scenario
	adds := func(m cfo.ForecastMonth) {
		t.Helper()
		var fixed, sav, spend, other money.Cents
		for _, x := range m.Lines {
			switch x.Kind {
			case "fixed":
				fixed += x.Amount
			case "saving":
				sav += x.Amount
			case "spending":
				spend += x.Amount
			case "other":
				other += x.Amount
			}
		}
		if fixed != m.Fixed || sav != m.Saving || spend != m.Spending || other != m.Other {
			t.Errorf("%s lines %v/%v/%v/%v, totals %v/%v/%v/%v", m.Month, fixed, sav, spend, other, m.Fixed, m.Saving, m.Spending, m.Other)
		}
	}
	for _, f := range []*cfo.Forecast{base, alt} {
		for _, m := range f.Months {
			adds(m)
		}
	}
	// December: alimony paid already, so nothing of it is still to come.
	if dec := base.Months[0]; dec.Fixed != 0 || lineIn(dec, "Alimony").Amount != 0 {
		t.Errorf("december fixed %v", dec.Fixed)
	}
	jan, feb := month(t, alt, "2027-01"), month(t, alt, "2027-02")
	if jan.Spending != E(500) || feb.Spending != E(450) || feb.Saving != E(600) || jan.Saving != E(1000) {
		t.Errorf("jan %v/%v feb %v/%v", jan.Spending, jan.Saving, feb.Spending, feb.Saving)
	}
	if bjan := month(t, base, "2027-01"); bjan.Saving != E(1000) || len(base.Compare) == 0 || alt.Compare != nil {
		t.Errorf("baseline jan saving %v, compare %d/%d", bjan.Saving, len(base.Compare), len(alt.Compare))
	}
	mar := month(t, alt, "2027-03")
	if len(mar.Dated) != 1 || mar.Dated[0].Label != "Bike" {
		t.Errorf("march dated %+v", mar.Dated)
	}
}

// Goals and lines that change under them: a goal whose line is archived is
// added to the forecast again and can still be saved; money set aside for
// a goal still counts once it is linked; two goals on one line share what
// the line adds; the fund held for a goal leaves cash in the goal's month.
func TestLinkedGoalsFollowTheirLines(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	Bal(t, d, "swed", "2026-12-05", 10000)
	travel := planLine(t, d, plan.Budget{Name: "Travel", Kind: "spending", Categories: []string{"travel"}, Fund: true, StartMonth: "2026-11", Amount: E(500)})
	ski := goals.Goal{Name: "Ski", Target: E(2000), TargetDate: "2027-03-06", Status: "active", FundingLineID: travel.ID}
	summer := goals.Goal{Name: "Summer", Target: E(2000), TargetDate: "2027-06-01", Status: "active", FundingLineID: travel.ID}
	for _, g := range []*goals.Goal{&ski, &summer} {
		if err := goals.Save(d, g); err != nil {
			t.Fatal(err)
		}
	}
	if err := goals.AddMove(d, &goals.Move{GoalID: ski.ID, Month: "2026-11", Amount: E(300), Kind: "manual"}); err != nil {
		t.Fatal(err)
	}
	gp, err := goals.Build(d, "", now)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]goals.Goal{}
	for _, g := range gp.Goals {
		byName[g.Name] = g
	}
	// Ski: €2,000 − €300 set aside − €1,000 in the fund (Nov + Dec) = €700,
	// and Travel adds €1,500 by March: on track. Summer gets what is left of
	// Travel's additions to June (€3,000 − €700) against €2,000: on track
	// only because Ski's share came off first.
	if s := byName["Ski"]; s.Remaining != E(700) || s.Fund.Held != E(1000) || s.Outlook.Tone != "good" {
		t.Errorf("ski %+v %+v", s, s.Outlook)
	}
	if s := byName["Summer"]; s.Remaining != E(2000) || s.Fund.Held != 0 || s.Outlook.Tone != "good" || s.Outlook.Text != "On track for June 2027: Travel adds €2,300 by then" {
		t.Errorf("summer %+v %+v", s, s.Outlook)
	}
	f, err := cfo.PlanForecast(d, now, 6, nil, cfo.PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mar := month(t, f, "2027-03")
	if len(mar.Dated) != 1 || mar.Dated[0].Kind != "fund" || mar.Dated[0].Amount != E(1000) {
		t.Errorf("march dated %+v", mar.Dated)
	}

	// Archive Travel: the link goes, the goals are added as goals again, and
	// saving a goal still works.
	travel.Archived = true
	if err := plan.Save(d, &travel, ""); err != nil {
		t.Fatal(err)
	}
	got, _ := goals.Get(d, ski.ID)
	if got.FundingLineID != 0 {
		t.Fatalf("link kept on an archived line: %+v", got)
	}
	got.Status = "bought"
	if err := goals.Save(d, &got); err != nil {
		t.Errorf("saving a goal after its line was archived: %v", err)
	}
	f2, _ := cfo.PlanForecast(d, now, 7, nil, cfo.PlanOptions{})
	found := false
	for _, it := range month(t, f2, "2027-06").Dated {
		found = found || (it.Kind == "goal" && it.Label == "Summer")
	}
	if !found {
		t.Errorf("summer not back in the forecast: %+v", month(t, f2, "2027-06").Dated)
	}
}

// Tax due comes out in April, before the 1 May deadline; a refund (the 3rd
// pillar's relief beating the tax) comes in May at the earliest.
func TestPlanForecastPutsATaxRefundInMay(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	st := plan.LoadSettings(d)
	st.IncomeMode, st.GrossSalary = "gross", E(3000)
	plan.SaveSettings(d, st)
	for _, m := range []string{"2026-04", "2026-05", "2026-06"} {
		Tx(t, d, ledger.Tx{Date: m + "-10", Kind: "transfer", Amount: E(500), Category: "transfer.pension", AccountID: "swed", ToAccountID: "artea"})
	}
	yes := true
	cfo.SaveTaxSettings(d, cfo.TaxSettings{Pillar3Before2025: &yes})
	f, err := cfo.PlanForecast(d, now, 7, nil, cfo.PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var where string
	for _, m := range f.Months {
		for _, it := range m.Dated {
			if it.Kind == "tax" {
				where = m.Month
				if it.Amount >= 0 {
					t.Errorf("expected a refund, got %+v", it)
				}
			}
		}
	}
	if where != "2027-05" {
		t.Errorf("refund in %q", where)
	}
}

// Planned one-offs in the forecast: on a monthly line at full amount in
// their month; on a fund on their date, with the fund's regular spending
// lowered by a twelfth of them so the year's total stays the line's. The
// cash calendar puts the big ones on their dates.
func TestPlannedOneOffsInTheForecastAndCalendar(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	Bal(t, d, "swed", "2026-12-05", 9000)
	dating := planLine(t, d, plan.Budget{Name: "Dating", Kind: "spending", Categories: []string{"dating"}, Amount: E(250)})
	travel := planLine(t, d, plan.Budget{Name: "Travel", Kind: "spending", Categories: []string{"travel"}, Fund: true, StartMonth: "2026-11", Amount: E(650)})
	for _, p := range []plan.PlannedItem{
		{LineID: dating.ID, Date: "2027-03-20", Amount: E(150), Label: "Kristina's birthday"},
		{LineID: travel.ID, Date: "2027-01-12", Amount: E(1526), Label: "Novaturas balance"},
	} {
		if err := plan.SavePlanned(d, &p); err != nil {
			t.Fatal(err)
		}
	}
	f, err := cfo.PlanForecast(d, now, 6, nil, cfo.PlanOptions{NoUsage: true})
	if err != nil {
		t.Fatal(err)
	}
	if mar := lineIn(month(t, f, "2027-03"), "Dating"); mar.Amount != E(400) || mar.Source != "line + planned: Kristina's birthday" {
		t.Errorf("march dating %+v", mar)
	}
	if feb := lineIn(month(t, f, "2027-02"), "Dating"); feb.Amount != E(250) {
		t.Errorf("february dating %+v", feb)
	}
	regular := E(650) - E(1526)/12
	if jan := lineIn(month(t, f, "2027-01"), "Travel"); jan.Amount != regular+E(1526) {
		t.Errorf("january travel %+v, want %v", jan, regular+E(1526))
	}
	if feb := lineIn(month(t, f, "2027-02"), "Travel"); feb.Amount != regular {
		t.Errorf("february travel %+v", feb)
	}
	cal, err := cfo.CashFlowCalendar(d, now, 60)
	if err != nil {
		t.Fatal(err)
	}
	var seen bool
	for _, day := range cal.Days {
		for _, e := range day.Events {
			if e.Kind == "planned" {
				seen = true
				if day.Date != "2027-01-12" || e.Amount != -E(1526) {
					t.Errorf("planned event %s %+v", day.Date, e)
				}
			}
		}
	}
	if !seen {
		t.Error("the €1,526 planned one-off is not on the calendar")
	}
}

// A yearly line's planned one-off comes out in full in its month; a
// planned one-off already paid but not yet confirmed isn't taken off the
// calendar again; a fund paying a planned one-off and a linked goal counts
// the money once — the planned one takes the fund first.
func TestPlannedOneOffsAreCountedOnce(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	Bal(t, d, "swed", "2026-12-05", 9000)
	car := planLine(t, d, plan.Budget{Name: "Car", Kind: "spending", Categories: []string{"transport"}, Period: "yearly", Amount: E(1200)})
	plan.SavePlanned(d, &plan.PlannedItem{LineID: car.ID, Date: "2027-03-14", Amount: E(525), Label: "Service"})
	f, _ := cfo.PlanForecast(d, now, 6, nil, cfo.PlanOptions{NoUsage: true})
	if mar := lineIn(month(t, f, "2027-03"), "Car"); mar.Amount != E(100+525) {
		t.Errorf("yearly line in march %+v", mar)
	}

	travel := planLine(t, d, plan.Budget{Name: "Travel", Kind: "spending", Categories: []string{"travel"}, Fund: true, StartMonth: "2026-11", Amount: E(650)})
	plan.SavePlanned(d, &plan.PlannedItem{LineID: travel.ID, Date: "2026-12-04", Amount: E(800), Label: "Flights", Tags: []string{"trip:ski"}})
	Tx(t, d, ledger.Tx{Date: "2026-12-03", Amount: E(800), Category: "travel", Tags: []string{"trip:ski"}, AccountID: "swed"})
	cal, err := cfo.CashFlowCalendar(d, now, 30)
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range cal.Days {
		for _, e := range day.Events {
			if e.Kind == "planned" {
				t.Errorf("paid flights taken off again on %s: %+v", day.Date, e)
			}
		}
	}

	// Travel holds €1,300 − €800 flights spent = €500; a €1,526 balance
	// planned in January takes it, so the linked trip gets nothing held.
	plan.SavePlanned(d, &plan.PlannedItem{LineID: travel.ID, Date: "2027-01-12", Amount: E(1526), Label: "Balance"})
	trip := goals.Goal{Name: "Ski", Target: E(3000), TargetDate: "2027-03-01", Status: "active", FundingLineID: travel.ID}
	if err := goals.Save(d, &trip); err != nil {
		t.Fatal(err)
	}
	gp, _ := goals.Build(d, "", now)
	for _, g := range gp.Goals {
		if g.ID == trip.ID && (g.Fund == nil || g.Fund.Held != 0) {
			t.Errorf("goal holds fund money a planned one-off takes: %+v", g.Fund)
		}
	}
}

// The forecast follows a seasonal line's months and a month's exception,
// and says so in each amount's source.
func TestPlanForecastFollowsTheSeason(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	season := [12]float64{2, 2, 2, 1, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5, 1.5} // adds to 12
	u := planLine(t, d, plan.Budget{Name: "Utilities", Kind: "spending", Categories: []string{"utilities"}, Amount: E(200), Season: &season})
	if err := plan.SaveOverride(d, u.ID, "2027-03", E(300)); err != nil {
		t.Fatal(err)
	}
	f, err := cfo.PlanForecast(d, now, 6, nil, cfo.PlanOptions{NoUsage: true})
	if err != nil {
		t.Fatal(err)
	}
	if feb := lineIn(month(t, f, "2027-02"), "Utilities"); feb.Amount != E(400) || feb.Source != "line × 2.00 season" {
		t.Errorf("february %+v", feb)
	}
	if mar := lineIn(month(t, f, "2027-03"), "Utilities"); mar.Amount != E(300) || mar.Source != "this month only" {
		t.Errorf("march %+v", mar)
	}
	if may := lineIn(month(t, f, "2027-05"), "Utilities"); may.Amount != E(100) {
		t.Errorf("may %+v", may)
	}
	r, _ := cfo.BudgetReport(d, "2027-02", now)
	for _, l := range r.Lines {
		if l.ID == u.ID && (l.Budgeted != E(400) || l.Amount != E(200) || l.AmountSource != "season × 2.00") {
			t.Errorf("february line budgeted %v amount %v source %q", l.Budgeted, l.Amount, l.AmountSource)
		}
	}
}
