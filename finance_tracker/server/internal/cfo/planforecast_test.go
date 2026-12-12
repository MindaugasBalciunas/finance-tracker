package cfo_test

import (
	"database/sql"
	"encoding/json"
	"strings"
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
	// Travel puts €650 aside but spends nothing it hasn't planned: the trip
	// is the goal, out in March at what is left of it (€3,352 − €380).
	if mar := month(t, f, "2027-03"); len(mar.Dated) != 1 || mar.Dated[0].Kind != "goal" || mar.Dated[0].Amount != E(2972) {
		t.Errorf("march dated %+v", mar.Dated)
	}
	if feb := lineIn(month(t, f, "2027-02"), "Travel"); feb.Amount != 0 {
		t.Errorf("travel's set-aside counted as spent: %+v", feb)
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

	// History mode keeps the goal, and takes the tax out in April like the
	// plan (the declaration and payment are due 1 May).
	h, err := cfo.CompareForecast(d, now, 12, cfo.ModeHistory, nil)
	if err != nil {
		t.Fatal(err)
	}
	if h.Baseline.Mode != "history" || !hasTax(month(t, h.Baseline, "2027-04")) || hasTax(month(t, h.Baseline, "2027-05")) {
		t.Errorf("history mode tax: Apr %+v May %+v", month(t, h.Baseline, "2027-04").Dated, month(t, h.Baseline, "2027-05").Dated)
	}
	found := false
	for _, it := range month(t, h.Baseline, "2027-03").Dated {
		found = found || it.Kind == "goal"
	}
	if !found {
		t.Error("history mode lost the goal")
	}
	// History fills in only the variable spending: the alimony step from
	// January, the mortgage re-priced from March and the ETF step from June
	// are the plan's, as in plan mode.
	hb := h.Baseline
	if jan := month(t, hb, "2027-01"); jan.Fixed != hb.Assumed.Fixed+E(67) {
		t.Errorf("history january fixed %v, want %v + 67", jan.Fixed, hb.Assumed.Fixed)
	}
	if feb, mar := month(t, hb, "2027-02"), month(t, hb, "2027-03"); mar.Fixed-feb.Fixed != newPay-E(1361.66) {
		t.Errorf("history loan reset: feb %v mar %v, want +%v", feb.Fixed, mar.Fixed, newPay-E(1361.66))
	}
	if may, jun := month(t, hb, "2027-05"), month(t, hb, "2027-06"); jun.Saving-may.Saving != E(340) {
		t.Errorf("history ETF step: may %v june %v", may.Saving, jun.Saving)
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
	// The lines alone here: the plan's usual miss (the vet bill) is
	// TestPlanForecastAddsThePlansUsualMiss's.
	f, err := cfo.PlanForecast(d, now, 3, nil, cfo.PlanOptions{NoExtras: true})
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
	// A fund spends its usual unplanned month: €10 in six of twelve
	// months is a €5 median, not the €80 it puts aside.
	if g := lineIn(jan, "Gifts"); g.Amount != E(5) || g.Source != "fund: usual unplanned €5" {
		t.Errorf("fund line %+v", g)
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
	if jan.Spending != E(60+48+5) {
		t.Errorf("spending %v", jan.Spending)
	}
	full, _ := cfo.PlanForecast(d, now, 3, nil, cfo.PlanOptions{NoUsage: true, NoExtras: true})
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
	// The fund puts money aside, the trip spends it: Ski in March in full.
	mar := month(t, f, "2027-03")
	if len(mar.Dated) != 1 || mar.Dated[0].Kind != "goal" || mar.Dated[0].Amount != E(2000) {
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
	// A fund with no history spends only what is planned on it.
	if jan := lineIn(month(t, f, "2027-01"), "Travel"); jan.Amount != E(1526) {
		t.Errorf("january travel %+v", jan)
	}
	if feb := lineIn(month(t, f, "2027-02"), "Travel"); feb.Amount != 0 {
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

// The bugs found on production data (2026-12-06): a goal whose trip is
// planned as one-offs on the lines isn't added again (K2); a fund's
// set-aside isn't spending, its planned one-offs and usual unplanned month
// are (K3); a seasonal line gets no usage factor from another season (K4);
// a planned income tax payment replaces the automatic estimate (K5).
func TestProductionForecastBugs(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	st := plan.LoadSettings(d)
	st.IncomeMode, st.GrossSalary = "gross", E(8400)
	plan.SaveSettings(d, st)
	Bal(t, d, "swed", "2026-12-06", 9000)
	Tx(t, d, ledger.Tx{Date: "2026-06-30", Amount: E(600), Category: "investment_income", AccountID: "swed"}) // some tax due
	travel := planLine(t, d, plan.Budget{Name: "Travel", Kind: "spending", Categories: []string{"travel"}, Fund: true, StartMonth: "2026-11", Amount: E(650)})
	leisure := planLine(t, d, plan.Budget{Name: "Leisure", Kind: "spending", Categories: []string{"leisure", "shopping"}, Amount: E(180)})
	fees := planLine(t, d, plan.Budget{Name: "Finance & fees", Kind: "spending", Categories: []string{"finance"}, Fund: true, StartMonth: "2026-11", Amount: E(50)})
	season := [12]float64{1.4, 1.76, 1.84, 1, 0.6, 0.6, 0.6, 0.6, 0.6, 0.6, 0.8, 1.6}
	util := planLine(t, d, plan.Budget{Name: "Utilities", Kind: "spending", Categories: []string{"utilities"}, Amount: E(230), Season: &season})
	for _, m := range []string{"2026-06", "2026-07", "2026-08", "2026-09", "2026-10", "2026-11"} {
		Tx(t, d, ledger.Tx{Date: m + "-05", Amount: E(70), Category: "utilities", AccountID: "swed"}) // summer-ish, well under its limit
	}
	for _, p := range []plan.PlannedItem{
		{LineID: travel.ID, Date: "2027-01-23", Amount: E(1526), Label: "Novaturas", Tags: []string{"trip:italy"}},
		{LineID: travel.ID, Date: "2027-03-06", Amount: E(470), Label: "Rental", Tags: []string{"trip:italy"}},
		{LineID: leisure.ID, Date: "2027-01", Amount: E(186), Label: "Ski clothes", Tags: []string{"trip:italy"}},
		{LineID: fees.ID, Date: "2027-04-25", Amount: E(1412), Label: "GPM primoka", Category: "finance.taxes"},
	} {
		if err := plan.SavePlanned(d, &p); err != nil {
			t.Fatal(err)
		}
	}
	trip := goals.Goal{Name: "Italy skiing", Target: E(2500), TargetDate: "2027-03-06", Tag: "trip:italy", Status: "active"}
	goals.Save(d, &trip)

	f, err := cfo.PlanForecast(d, now, 6, nil, cfo.PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// K2: €2,500 − €2,182 planned under its tag = €318 still to come.
	var goal *cfo.ForecastItem
	for _, it := range month(t, f, "2027-03").Dated {
		if it.Kind == "goal" {
			it := it
			goal = &it
		}
	}
	if goal == nil || goal.Amount != E(318) {
		t.Errorf("K2 goal %+v", goal)
	}
	// K3: Travel spends Novaturas in January and nothing in February.
	if jan, feb := lineIn(month(t, f, "2027-01"), "Travel"), lineIn(month(t, f, "2027-02"), "Travel"); jan.Amount != E(1526) || feb.Amount != 0 {
		t.Errorf("K3 travel jan %+v feb %+v", jan, feb)
	}
	// K4: February's utilities at the season, no summer usage factor.
	if feb := lineIn(month(t, f, "2027-02"), "Utilities"); feb.Amount != money.FromFloat(230*util.Season[1]) {
		t.Errorf("K4 utilities feb %+v", feb)
	}
	// K5: one €1,412 in April, the planned one; no automatic estimate.
	for _, m := range f.Months {
		for _, it := range m.Dated {
			if it.Kind == "tax" {
				t.Errorf("K5 automatic tax in %s: %+v", m.Month, it)
			}
		}
	}
	if apr := lineIn(month(t, f, "2027-04"), "Finance & fees"); apr.Amount != E(1412) {
		t.Errorf("K5 april fees %+v", apr)
	}
}

// Review of the 3.9.1 fixes: a one-off paid by an untagged payment still
// counts against its goal; a fund that starts next month spends its usual
// month from then; a goal linked to a monthly line isn't added on top; a
// planned property tax leaves the income tax estimate in; trip spending
// this month doesn't use up a fund's unpaid one-off.
func TestForecastFixesHoldInTheirEdgeCases(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	st := plan.LoadSettings(d)
	st.IncomeMode, st.GrossSalary = "gross", E(8400)
	plan.SaveSettings(d, st)
	Bal(t, d, "swed", "2026-12-06", 9000)
	Tx(t, d, ledger.Tx{Date: "2026-06-30", Amount: E(600), Category: "investment_income", AccountID: "swed"})
	travel := planLine(t, d, plan.Budget{Name: "Travel", Kind: "spending", Categories: []string{"travel"}, Fund: true, StartMonth: "2026-11", Amount: E(650)})
	planLine(t, d, plan.Budget{Name: "Car", Kind: "spending", Categories: []string{"transport"}, Fund: true, StartMonth: "2027-01", Amount: E(160)})
	home := planLine(t, d, plan.Budget{Name: "Home", Kind: "spending", Categories: []string{"housing"}, Amount: E(300)})
	fees := planLine(t, d, plan.Budget{Name: "Fees", Kind: "spending", Categories: []string{"finance"}, Amount: E(50)})
	for _, m := range []string{"2026-06", "2026-07", "2026-08", "2026-09", "2026-10", "2026-11"} {
		Tx(t, d, ledger.Tx{Date: m + "-08", Amount: E(120), Category: "transport", AccountID: "swed"})
	}
	// Paid by a payment the bank names Novaturas, without the trip tag.
	nov := plan.PlannedItem{LineID: travel.ID, Date: "2026-12-01", Amount: E(500), Label: "Deposit", Tags: []string{"trip:italy"}, Merchant: "Novaturas"}
	plan.SavePlanned(d, &nov)
	paid := Tx(t, d, ledger.Tx{Date: "2026-12-01", Amount: E(500), Category: "travel", Merchant: "Novaturas", AccountID: "swed"})
	if _, err := plan.Match(d, nov.ID, []int64{paid.ID}); err != nil {
		t.Fatal(err)
	}
	// This month: €300 unpaid on Travel, €200 of trip spending already done.
	plan.SavePlanned(d, &plan.PlannedItem{LineID: travel.ID, Date: "2026-12-20", Amount: E(300), Label: "Flights", Tags: []string{"trip:italy"}})
	Tx(t, d, ledger.Tx{Date: "2026-12-03", Amount: E(200), Category: "travel", Tags: []string{"trip:italy"}, AccountID: "swed"})
	plan.SavePlanned(d, &plan.PlannedItem{LineID: fees.ID, Date: "2027-03-15", Amount: E(120), Label: "Property tax", Category: "finance.taxes"})
	trip := goals.Goal{Name: "Italy", Target: E(1500), TargetDate: "2027-03-06", Tag: "trip:italy", Status: "active"}
	sofa := goals.Goal{Name: "Sofa", Target: E(1500), TargetDate: "2027-04-01", Status: "active", FundingLineID: home.ID}
	goals.Save(d, &trip)
	if err := goals.Save(d, &sofa); err != nil {
		t.Fatal(err)
	}
	f, err := cfo.PlanForecast(d, now, 6, nil, cfo.PlanOptions{NoUsage: true})
	if err != nil {
		t.Fatal(err)
	}
	// Italy: €1,500 − €200 spent under the tag − €500 deposit (untagged
	// payment) − €300 flights still planned = €500.
	var italy, sofaItem, tax money.Cents
	for _, m := range f.Months {
		for _, it := range m.Dated {
			switch {
			case it.Label == "Italy":
				italy = it.Amount
			case it.Label == "Sofa":
				sofaItem = it.Amount
			case it.Kind == "tax":
				tax = it.Amount
			}
		}
	}
	if italy != E(500) {
		t.Errorf("italy %v", italy)
	}
	if sofaItem != 0 {
		t.Errorf("a goal on a monthly line added on top: %v", sofaItem)
	}
	if tax <= 0 {
		t.Error("a planned property tax dropped the income tax estimate")
	}
	// Car becomes a fund in January: from then it spends its usual month —
	// €120 in six of the last twelve months is a €60 median.
	if jan := lineIn(month(t, f, "2027-01"), "Car"); jan.Amount != E(60) {
		t.Errorf("car in january %+v", jan)
	}
	// December's Travel: the €300 flights still to pay, whatever the trip
	// spending so far (usual unplanned is €0).
	if dec := lineIn(f.Months[0], "Travel"); dec.Amount != E(300) {
		t.Errorf("december travel %+v", dec)
	}
}

// A year of €400 food a month against a €300 food line, plus a €600 trip in
// two of the months that no line planned: the plan misses by €100 + €100
// (€1,200 ÷ 12) a month. The forecast adds half of that miss (backtested:
// the full miss over-corrects) as its own line, with where it comes from — and
// a plan that real months stay inside gets nothing added. Fixed lines and
// income tax never count toward the miss.
func TestPlanForecastAddsThePlansUsualMiss(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	planLine(t, d, plan.Budget{Name: "Food", Kind: "spending", Categories: []string{"food"}, Amount: E(300)})
	planLine(t, d, plan.Budget{Name: "Alimony", Kind: "fixed", Categories: []string{"kids.alimony"}, Amount: E(1000)})
	for m := 1; m <= 12; m++ {
		ym := now.AddDate(0, -m, 0).Format("2006-01")
		Tx(t, d, ledger.Tx{Date: ym + "-05", Amount: E(400), Category: "food.groceries", AccountID: "swed"})
		Tx(t, d, ledger.Tx{Date: ym + "-17", Amount: E(1000), Category: "kids.alimony", AccountID: "swed"})
	}
	Tx(t, d, ledger.Tx{Date: "2026-05-20", Amount: E(600), Category: "travel.flights", AccountID: "swed"})
	Tx(t, d, ledger.Tx{Date: "2026-09-20", Amount: E(600), Category: "travel.flights", AccountID: "swed"})
	Tx(t, d, ledger.Tx{Date: "2026-04-28", Amount: E(1500), Category: "finance.taxes", AccountID: "swed"})
	f, err := cfo.PlanForecast(d, now, 3, nil, cfo.PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	jan := month(t, f, "2027-01")
	x := lineIn(jan, "Unplanned extras")
	// Food's usage is 1.0 (it overspends), travel has no line: its median
	// month is €0, so the trips are all miss.
	if x.Amount != E(100) || x.Kind != "other" || !strings.Contains(x.Source, "€200") {
		t.Errorf("extras %+v, want €100 a month (half of €200)", x)
	}
	if jan.Other != x.Amount {
		t.Errorf("other %v, want just the extras %v (travel's median month is €0)", jan.Other, x.Amount)
	}
	without, _ := cfo.PlanForecast(d, now, 3, nil, cfo.PlanOptions{NoExtras: true})
	if month(t, without, "2027-01").End <= jan.End {
		t.Errorf("cash with the miss %v, without %v: the miss must lower it", jan.End, month(t, without, "2027-01").End)
	}

	// A plan real months stay inside: nothing is added.
	d2 := DB(t)
	planLine(t, d2, plan.Budget{Name: "Food", Kind: "spending", Categories: []string{"food"}, Amount: E(500)})
	for m := 1; m <= 12; m++ {
		Tx(t, d2, ledger.Tx{Date: now.AddDate(0, -m, 0).Format("2006-01") + "-05", Amount: E(400), Category: "food.groceries", AccountID: "swed"})
	}
	f2, _ := cfo.PlanForecast(d2, now, 3, nil, cfo.PlanOptions{})
	if x := lineIn(month(t, f2, "2027-01"), "Unplanned extras"); x.Amount != 0 {
		t.Errorf("a plan with room got extras %+v", x)
	}
}

// A €600 yearly insurance no line covers is dated in its own month by the
// forecast. It must not also count toward the plan's usual miss, or it
// would come out twice: once in June and €25 more in every month.
func TestPlanForecastDoesNotCountADatedYearlyBillAsMiss(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	planLine(t, d, plan.Budget{Name: "Food", Kind: "spending", Categories: []string{"food"}, Amount: E(500)})
	for m := 1; m <= 24; m++ {
		Tx(t, d, ledger.Tx{Date: now.AddDate(0, -m, 0).Format("2006-01") + "-05", Amount: E(400), Category: "food.groceries", AccountID: "swed"})
	}
	for _, day := range []string{"2024-06-14", "2025-06-14", "2026-06-14"} {
		Tx(t, d, ledger.Tx{Date: day, Amount: E(600), Category: "transport.car_fees", AccountID: "swed", Merchant: "If Insurance"})
	}
	f, err := cfo.PlanForecast(d, now, 7, nil, cfo.PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dated := false
	for _, it := range month(t, f, "2027-06").Dated {
		dated = dated || it.Amount == E(600)
	}
	if !dated {
		t.Fatalf("the insurance isn't dated in June: %+v", month(t, f, "2027-06").Dated)
	}
	if x := lineIn(month(t, f, "2027-01"), "Unplanned extras"); x.Amount != 0 {
		t.Errorf("the dated yearly bill counted as miss too: %+v", x)
	}
}

// A trip goal's planned one-offs are part of it: plan mode spends them on
// their lines, history mode dates them in their months, and only the rest
// is the goal's — in the forecasts (still to pay: price − spent − planned)
// and on the wish list and next euro (still to save: price − saved −
// planned; spending under the tag comes out of what was saved). Italy was
// €2,972 in March in history mode and next euro, €30 in plan mode.
func TestATripsPlannedOneOffsComeOffItsGoalEverywhere(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	Bal(t, d, "swed", "2026-12-05", 6000)
	travel := planLine(t, d, plan.Budget{Name: "Travel", Kind: "spending", Categories: []string{"travel"}, Fund: true, StartMonth: "2026-11", Amount: E(650)})
	tag := "trip:italy-ski-2027"
	Tx(t, d, ledger.Tx{Date: "2026-11-20", Amount: E(380), Category: "shopping.clothing", Tags: []string{tag}, AccountID: "swed"})
	for _, p := range []plan.PlannedItem{
		{LineID: travel.ID, Date: "2027-01-10", Amount: E(1636), Label: "Novaturas balance", Category: "travel", Tags: []string{tag}},
		{LineID: travel.ID, Date: "2027-02", Amount: E(650), Label: "Ferry and lift pass", Category: "travel", Tags: []string{tag}},
		{LineID: travel.ID, Date: "2027-03-01", Amount: E(470), Label: "Rentals", Category: "travel", Tags: []string{tag}},
		{LineID: travel.ID, Date: "2027-02", Amount: E(99), Label: "Not this trip", Category: "travel"},
	} {
		p := p
		if err := plan.SavePlanned(d, &p); err != nil {
			t.Fatal(err)
		}
	}
	ski := goals.Goal{Name: "Italy skiing", Target: E(3352), TargetDate: "2027-03-06", Tag: tag, Status: "active"}
	if err := goals.Save(d, &ski); err != nil {
		t.Fatal(err)
	}
	const rest = 3352 - 380 - 1636 - 650 - 470 // €216

	goalNow := func() goals.Goal {
		gs, err := goals.ListAt(d, now)
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range gs {
			if g.ID == ski.ID {
				return g
			}
		}
		t.Fatal("goal gone")
		return goals.Goal{}
	}
	if g := goalNow(); g.Planned != E(2756) || g.Remaining != E(3352-2756) {
		t.Errorf("goal planned %v remaining %v", g.Planned, g.Remaining)
	}
	goalIn := func(fm cfo.ForecastMonth) (c money.Cents) {
		for _, it := range fm.Dated {
			if it.Kind == "goal" {
				c += it.Amount
			}
		}
		return c
	}
	p, err := cfo.CompareForecast(d, now, 12, cfo.ModePlan, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := goalIn(month(t, p.Baseline, "2027-03")); got != E(rest) {
		t.Errorf("plan mode march goal %v, want %v", got, E(rest))
	}
	h, err := cfo.CompareForecast(d, now, 12, cfo.ModeHistory, nil)
	if err != nil {
		t.Fatal(err)
	}
	for m, want := range map[string]float64{"2027-01": 1636, "2027-02": 650, "2027-03": 470 + rest} {
		if got := goalIn(month(t, h.Baseline, m)); got != E(want) {
			t.Errorf("history %s goal %v, want %v (%+v)", m, got, E(want), month(t, h.Baseline, m).Dated)
		}
	}
	// An overdue planned one-off never matched is not counted (same window
	// as the forecasts: from this month on).
	old := plan.PlannedItem{LineID: travel.ID, Date: "2026-10", Amount: E(400), Label: "Old deposit", Category: "travel", Tags: []string{tag}}
	if err := plan.SavePlanned(d, &old); err != nil {
		t.Fatal(err)
	}
	if g := goalNow(); g.Planned != E(2756) {
		t.Errorf("an overdue item counted: planned %v", g.Planned)
	}
	// Leaving the goal out of a what-if leaves its planned one-offs out too.
	s, err := cfo.CompareForecast(d, now, 12, cfo.ModeHistory, &cfo.Scenario{SkipGoals: []int64{ski.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if got := goalIn(month(t, s.Scenario, "2027-01")); got != 0 {
		t.Errorf("skipped goal still dated in january: %v", got)
	}
}

// Paying a planned one-off with a payment under the trip's tag doesn't put
// it back on what the goal still needs: the €1,636 balance matched in
// January was the line's money, as it was while planned. The forecast
// counts it as spent instead, and its March remainder doesn't move.
func TestMatchingATripsPlannedOneOffKeepsTheGoalWhereItWas(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	Bal(t, d, "swed", "2026-12-05", 6000)
	travel := planLine(t, d, plan.Budget{Name: "Travel", Kind: "spending", Categories: []string{"travel"}, Fund: true, StartMonth: "2026-11", Amount: E(650)})
	tag := "trip:italy-ski-2027"
	bal := plan.PlannedItem{LineID: travel.ID, Date: "2026-12-04", Amount: E(1636), Label: "Novaturas balance", Category: "travel", Tags: []string{tag}}
	if err := plan.SavePlanned(d, &bal); err != nil {
		t.Fatal(err)
	}
	ski := goals.Goal{Name: "Italy skiing", Target: E(3352), TargetDate: "2027-03-06", Tag: tag, Status: "active"}
	if err := goals.Save(d, &ski); err != nil {
		t.Fatal(err)
	}
	read := func() goals.Goal {
		gs, err := goals.ListAt(d, now)
		if err != nil {
			t.Fatal(err)
		}
		return gs[0]
	}
	marchGoal := func() (c money.Cents) {
		f, err := cfo.CompareForecast(d, now, 6, cfo.ModePlan, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range month(t, f.Baseline, "2027-03").Dated {
			if it.Kind == "goal" {
				c += it.Amount
			}
		}
		return c
	}
	before, beforeMar := read().Remaining, marchGoal()
	if before != E(3352-1636) || beforeMar != E(3352-1636) {
		t.Fatalf("before: remaining %v march %v", before, beforeMar)
	}
	paid := Tx(t, d, ledger.Tx{Date: "2026-12-04", Amount: E(1636), Category: "travel", Merchant: "Novaturas", Tags: []string{tag}, AccountID: "swed"})
	if _, err := plan.Match(d, bal.ID, []int64{paid.ID}); err != nil {
		t.Fatal(err)
	}
	if g := read(); g.Remaining != before || g.Spent != E(1636) || g.Planned != 0 {
		t.Errorf("after matching: remaining %v (was %v) spent %v planned %v", g.Remaining, before, g.Spent, g.Planned)
	}
	if got := marchGoal(); got != beforeMar {
		t.Errorf("forecast march goal moved %v → %v", beforeMar, got)
	}
}

// A mortgage reset whose first new payment falls in the current month still
// re-prices history mode, as it does the plan.
func TestHistoryModeKeepsAResetThatStartsThisMonth(t *testing.T) {
	d := DB(t)
	now := time.Date(2027, 3, 5, 12, 0, 0, 0, time.UTC)
	setLoan(t, d, `{"base_rate":2.65,"margin":1.3,"monthly_payment":1361.66,"payment_day":17,"rate_reset_date":"2027-03-10","end_date":"2052-07-17","forecast_base_rate":3.07}`)
	Bal(t, d, "mortgage", "2027-02-18", -261000)
	Bal(t, d, "swed", "2027-03-05", 6000)
	planLine(t, d, plan.Budget{Name: "Loan payments", Kind: "fixed", Categories: []string{"transfer.debt"}, Amount: E(1361.66)})
	p, err := cfo.CompareForecast(d, now, 4, cfo.ModePlan, nil)
	if err != nil {
		t.Fatal(err)
	}
	h, err := cfo.CompareForecast(d, now, 4, cfo.ModeHistory, nil)
	if err != nil {
		t.Fatal(err)
	}
	pa, ha := month(t, p.Baseline, "2027-04"), month(t, h.Baseline, "2027-04")
	if pa.Fixed == E(1361.66) || ha.Fixed != pa.Fixed {
		t.Errorf("april fixed: plan %v history %v", pa.Fixed, ha.Fixed)
	}
}

// The range around the plan forecast: how far the past year's months spread
// around their average miss. Ten months missed by €100 (food) and two by
// €700 (a trip): the average is €200, so a future month is €100 under it or
// €500 over, one in six a trip. Over December's last 20 days (scaled),
// January and February, the 10th percentile is no trip (€264.52 better than
// the line) and the 90th one trip in a full month (€335.48 worse).
func TestPlanForecastHasARangeFromThePastYearsMisses(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	planLine(t, d, plan.Budget{Name: "Food", Kind: "spending", Categories: []string{"food"}, Amount: E(300)})
	for m := 1; m <= 12; m++ {
		ym := now.AddDate(0, -m, 0).Format("2006-01")
		Tx(t, d, ledger.Tx{Date: ym + "-05", Amount: E(400), Category: "food.groceries", AccountID: "swed"})
	}
	Tx(t, d, ledger.Tx{Date: "2026-05-20", Amount: E(600), Category: "travel.flights", AccountID: "swed"})
	Tx(t, d, ledger.Tx{Date: "2026-09-20", Amount: E(600), Category: "travel.flights", AccountID: "swed"})
	f, err := cfo.PlanForecast(d, now, 3, nil, cfo.PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	feb := month(t, f, "2027-02")
	near := func(a, b money.Cents) bool { return a-b <= 1 && b-a <= 1 }
	if feb.EndLow == nil || feb.EndHigh == nil || !near(*feb.EndLow, feb.End-E(335.48)) || !near(*feb.EndHigh, feb.End+E(264.52)) {
		t.Fatalf("february range %v–%v around %v", feb.EndLow, feb.EndHigh, feb.End)
	}
	if f.LowestLow > f.Lowest || f.Band == "" {
		t.Errorf("lowest low %v lowest %v band %q", f.LowestLow, f.Lowest, f.Band)
	}
	again, _ := cfo.PlanForecast(d, now, 3, nil, cfo.PlanOptions{})
	for i := range f.Months {
		if *f.Months[i].EndLow != *again.Months[i].EndLow {
			t.Error("the range changes between runs")
		}
	}
	// Without a year of misses there is no range.
	none, _ := cfo.PlanForecast(d, now, 3, nil, cfo.PlanOptions{NoExtras: true})
	if none.Months[0].EndLow != nil || none.Band != "" {
		t.Error("a range without the misses")
	}
}
