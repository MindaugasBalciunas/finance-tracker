package cfo_test

import (
	"testing"
	"time"

	"ft/internal/cfo"
	"ft/internal/ledger"
	"ft/internal/plan"
	. "ft/internal/testutil"
)

// The owner on 11 Dec 2026: the ETF line sends €1,000 to IBKR early each
// month, but in uneven amounts (€1,000, €2,000, €3,100), so the recurring
// list never detects it. December's has gone; January's leaves on the 2nd,
// before pay on the 10th. The calendar must show it on its day, the cash
// plan must take it off Swedbank before payday, and the emergency check
// must count it as committed — on 11 Dec it called €1,149 spare that was
// going to IBKR.
func TestSavingLinesLeaveCashOnTheirUsualDay(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	st := plan.LoadSettings(d)
	st.IncomeMode, st.ManualIncome = "manual", E(6000)
	st.SalaryRules = []plan.SalaryRule{{From: "", PaidByDay: 10, InMonth: true}}
	plan.SaveSettings(d, st)
	etf := plan.Budget{Name: "ETF", Kind: "saving", Categories: []string{"transfer.invest"}, Amount: E(1000)}
	if err := plan.Save(d, &etf, ""); err != nil {
		t.Fatal(err)
	}
	amounts := []float64{1000, 2000, 3100, 1000, 2000, 1000}
	days := []string{"02", "01", "03", "02", "02", "01"}
	for m := 1; m <= 6; m++ {
		ym := now.AddDate(0, -m, 0).Format("2006-01")
		Tx(t, d, ledger.Tx{Date: ym + "-05", Kind: "income", Amount: E(6000), Category: "salary", AccountID: "swed"})
		Tx(t, d, ledger.Tx{Kind: "transfer", Date: ym + "-" + days[m-1], Amount: E(amounts[m-1]), Category: "transfer.invest", AccountID: "swed", ToAccountID: "ibkr"})
		Tx(t, d, ledger.Tx{Date: ym + "-12", Amount: E(900), Category: "food.groceries", AccountID: "swed"})
	}
	Tx(t, d, ledger.Tx{Date: "2026-12-03", Kind: "income", Amount: E(6000), Category: "salary", AccountID: "swed"})
	Tx(t, d, ledger.Tx{Kind: "transfer", Date: "2026-12-03", Amount: E(1000), Category: "transfer.invest", AccountID: "swed", ToAccountID: "ibkr"})
	Bal(t, d, "swed", "2026-12-11", 9000)

	c, err := cfo.CashFlowCalendar(d, now, 60)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, day := range c.Days {
		for _, e := range day.Events {
			if e.Label == "ETF" {
				if e.Amount != -E(1000) {
					t.Errorf("%s ETF %v, want −€1,000", day.Date, e.Amount)
				}
				got = append(got, day.Date)
			}
		}
	}
	// December's is done; January's and February's on the usual (median) day.
	if len(got) != 2 || got[0] != "2027-01-02" || got[1] != "2027-02-02" {
		t.Errorf("ETF on %v, want 2027-01-02 and 2027-02-02", got)
	}

	o, err := cfo.BuildOverview(d, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	if o.Cash.Payday != "2027-01-10" {
		t.Fatalf("payday %s", o.Cash.Payday)
	}
	found := false
	for _, a := range o.Cash.Accounts {
		for _, it := range a.Items {
			if a.ID == "swed" && it.Date == "2027-01-02" && it.Amount == -E(1000) && it.Kind == "transfer" {
				found = true
			}
		}
	}
	if !found {
		t.Errorf("the cash plan has no ETF transfer on 2 Jan: %+v", o.Cash.Accounts)
	}
	if e := o.EmergencyPlan; e == nil || e.Committed < E(1000) {
		t.Errorf("emergency plan doesn't count the ETF as committed: %+v", e)
	}
}

// A saving line a standing order already covers (Artea's €200 on the 10th,
// detected as a recurring transfer) is not added a second time.
func TestASavingLineWithAStandingOrderIsNotCountedTwice(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	pension := plan.Budget{Name: "Artea", Kind: "saving", Categories: []string{"transfer.pension"}, Amount: E(200)}
	if err := plan.Save(d, &pension, ""); err != nil {
		t.Fatal(err)
	}
	for m := 0; m <= 12; m++ {
		ym := now.AddDate(0, -m, 0).Format("2006-01")
		Tx(t, d, ledger.Tx{Kind: "transfer", Date: ym + "-10", Amount: E(200), Category: "transfer.pension", AccountID: "swed", ToAccountID: "artea", Merchant: "Artea"})
	}
	Bal(t, d, "swed", "2026-12-11", 5000)
	c, err := cfo.CashFlowCalendar(d, now, 40)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, day := range c.Days {
		for _, e := range day.Events {
			if e.Amount == -E(200) {
				n++
				if day.Date != "2027-01-10" {
					t.Errorf("pension on %s", day.Date)
				}
			}
		}
	}
	if n != 1 {
		t.Errorf("pension shown %d times in 40 days, want once", n)
	}
}

// Since v3.10.0 transfer.invest also matches money back out of a fund
// account. On 11 Dec €1,000 comes back from Swedbank's ETF account to
// Swedbank, and for months more came back than went in: the ETF line hasn't
// sent December's €1,000, and its usual move is still Swedbank → IBKR — not
// done by the withdrawal, and not flipped into money coming in.
func TestMoneyBackOutOfAFundDoesNotCountAsTheMonthsSaving(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	if _, err := ledger.SaveAccount(d, ledger.Account{ID: "swed_etf", Name: "Swedbank ETF", Kind: "brokerage", Liquid: true}); err != nil {
		t.Fatal(err)
	}
	etf := plan.Budget{Name: "ETF", Kind: "saving", Categories: []string{"transfer.invest"}, Amount: E(1000)}
	if err := plan.Save(d, &etf, ""); err != nil {
		t.Fatal(err)
	}
	uneven := []float64{1000, 2000, 3100, 1000, 2000, 1000} // never detected as recurring
	for m := 1; m <= 6; m++ {
		ym := now.AddDate(0, -m, 0).Format("2006-01")
		Tx(t, d, ledger.Tx{Kind: "transfer", Date: ym + "-02", Amount: E(uneven[m-1]), Category: "transfer.invest", AccountID: "swed", ToAccountID: "ibkr"})
		Tx(t, d, ledger.Tx{Kind: "transfer", Date: ym + "-01", Amount: E(1500), Category: "transfer.invest", AccountID: "swed_etf", ToAccountID: "swed"})
		Tx(t, d, ledger.Tx{Kind: "transfer", Date: ym + "-20", Amount: E(800), Category: "transfer.invest", AccountID: "ibkr", ToAccountID: "swed_etf"})
	}
	Tx(t, d, ledger.Tx{Kind: "transfer", Date: "2026-12-04", Amount: E(1000), Category: "transfer.invest", AccountID: "swed_etf", ToAccountID: "swed"})
	Bal(t, d, "swed", "2026-12-11", 9000)
	c, err := cfo.CashFlowCalendar(d, now, 40)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, day := range c.Days {
		for _, e := range day.Events {
			if e.Label == "ETF" {
				if e.Amount != -E(1000) {
					t.Errorf("%s ETF %v, want −€1,000 leaving cash", day.Date, e.Amount)
				}
				got = append(got, day.Date)
			}
		}
	}
	// December's hasn't gone (its day, the 2nd, has passed: tomorrow); January's on the 2nd.
	if len(got) != 2 || got[0] != "2026-12-12" || got[1] != "2027-01-02" {
		t.Errorf("ETF on %v, want 2026-12-12 and 2027-01-02", got)
	}
}
