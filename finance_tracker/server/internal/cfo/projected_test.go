package cfo_test

import (
	"testing"
	"time"

	"ft/internal/cfo"
	"ft/internal/ledger"
	"ft/internal/plan"
	. "ft/internal/testutil"
)

// €3,000 pay, a €1,200 Travel fund and food that usually takes €2,000 a
// month. After the fund's set-aside only €1,800 is free, so the month is
// heading over — but only because the set-aside can't all happen: before
// it the month ends in the black. The pulse says both, and the shortfall is
// what of the set-aside won't happen, never more than the set-aside.
func TestProjectedLeftSaysWhenOnlyTheFundSetAsidesFallShort(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	st := plan.LoadSettings(d)
	st.IncomeMode, st.ManualIncome = "manual", E(3000)
	plan.SaveSettings(d, st)
	travel := plan.Budget{Name: "Travel", Kind: "spending", Categories: []string{"travel"}, Fund: true, Amount: E(1200)}
	food := plan.Budget{Name: "Food", Kind: "spending", Categories: []string{"food"}, Amount: E(1800)}
	for _, b := range []*plan.Budget{&travel, &food} {
		if err := plan.Save(d, b, ""); err != nil {
			t.Fatal(err)
		}
	}
	for m := 0; m <= 6; m++ {
		ym := now.AddDate(0, -m, 0).Format("2006-01")
		Tx(t, d, ledger.Tx{Date: ym + "-01", Kind: "income", Amount: E(3000), Category: "salary", AccountID: "swed"})
		for day := 1; day <= 28; day++ {
			if m == 0 && day > 10 {
				break
			}
			Tx(t, d, ledger.Tx{Date: ym + "-" + two(day), Amount: E(2000.0 / 28), Category: "food.groceries", AccountID: "swed"})
		}
	}
	o, err := cfo.BuildOverview(d, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := o.Plan
	if p.FundSetAside != E(1200) || p.ProjectedLeft >= 0 {
		t.Fatalf("set-aside %v, projected left %v: want €1,200 and negative", p.FundSetAside, p.ProjectedLeft)
	}
	if p.ProjectedBeforeFunds != p.ProjectedLeft+p.FundSetAside || p.ProjectedBeforeFunds <= 0 {
		t.Errorf("before funds %v, want projected left %v + set-aside %v > 0", p.ProjectedBeforeFunds, p.ProjectedLeft, p.FundSetAside)
	}
	if p.FundsShortfall != -p.ProjectedLeft || p.FundsShortfall > p.FundSetAside {
		t.Errorf("shortfall %v (projected left %v, set-aside %v)", p.FundsShortfall, p.ProjectedLeft, p.FundSetAside)
	}
}

// When the spending itself overruns the month (food at €4,000 against
// €3,000 of pay), the shortfall is the whole set-aside, no more, and the
// month is short even before the funds — Home then says "heading for …
// over", not that only the set-asides fall short.
func TestFundsShortfallIsCappedAtTheSetAside(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	st := plan.LoadSettings(d)
	st.IncomeMode, st.ManualIncome = "manual", E(3000)
	plan.SaveSettings(d, st)
	travel := plan.Budget{Name: "Travel", Kind: "spending", Categories: []string{"travel"}, Fund: true, Amount: E(1200)}
	food := plan.Budget{Name: "Food", Kind: "spending", Categories: []string{"food"}, Amount: E(1800)}
	for _, b := range []*plan.Budget{&travel, &food} {
		if err := plan.Save(d, b, ""); err != nil {
			t.Fatal(err)
		}
	}
	for m := 0; m <= 6; m++ {
		ym := now.AddDate(0, -m, 0).Format("2006-01")
		Tx(t, d, ledger.Tx{Date: ym + "-01", Kind: "income", Amount: E(3000), Category: "salary", AccountID: "swed"})
		for day := 1; day <= 28; day++ {
			if m == 0 && day > 10 {
				break
			}
			Tx(t, d, ledger.Tx{Date: ym + "-" + two(day), Amount: E(4000.0 / 28), Category: "food.groceries", AccountID: "swed"})
		}
	}
	o, err := cfo.BuildOverview(d, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := o.Plan
	if p.ProjectedLeft >= -p.FundSetAside {
		t.Fatalf("projected left %v, set-aside %v: the setup should overrun more than the set-aside", p.ProjectedLeft, p.FundSetAside)
	}
	if p.FundsShortfall != p.FundSetAside || p.ProjectedBeforeFunds >= 0 {
		t.Errorf("shortfall %v (want the set-aside %v), before funds %v (want negative)", p.FundsShortfall, p.FundSetAside, p.ProjectedBeforeFunds)
	}
}

func two(n int) string {
	if n < 10 {
		return "0" + string(rune('0'+n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}
