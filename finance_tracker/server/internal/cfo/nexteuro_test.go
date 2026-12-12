package cfo_test

import (
	"testing"
	"time"

	"ft/internal/cfo"
	"ft/internal/ledger"
	. "ft/internal/testutil"
)

// A short buffer takes the first euros; then the 3rd pillar's 20% refund
// while it has room; investing (5% real + 2.5% − 2 = 5.5%) beats the 3.95%
// mortgage, so the mortgage only gets what's left — nothing here.
func TestNextEuroFillsBufferThenRefundThenBestReturn(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	for m := 1; m <= 12; m++ {
		day := now.AddDate(0, -m, 0).Format("2006-01") + "-20"
		Tx(t, d, ledger.Tx{Date: day, Amount: E(4000), Category: "salary", AccountID: "swed"})
		Tx(t, d, ledger.Tx{Date: day, Amount: E(1000), Category: "utilities.electricity", AccountID: "swed"})
	}
	Tx(t, d, ledger.Tx{Kind: "transfer", Date: "2026-03-01", Amount: E(1300), Category: "transfer.pension", AccountID: "swed", ToAccountID: "artea"})
	Tx(t, d, ledger.Tx{Kind: "transfer", Date: "2026-04-01", Amount: E(100), Category: "transfer.invest", AccountID: "swed", ToAccountID: "ibkr"})
	Bal(t, d, "swed", "2026-10-14", 2500)
	Bal(t, d, "house", "2022-01-01", 300000)
	Bal(t, d, "mortgage", "2026-10-01", -200000)
	yes := true
	cfo.SaveTaxSettings(d, cfo.TaxSettings{Pillar3Before2025: &yes})

	// The buffer is the plan's emergency fund: what an emergency could use
	// after what leaves before payday, against 3 months of essentials.
	o, err := cfo.BuildOverview(d, now, 0)
	if err != nil || o.EmergencyPlan == nil || o.EmergencyPlan.Gap <= 0 {
		t.Fatalf("emergency %+v %v", o.EmergencyPlan, err)
	}
	gap := o.EmergencyPlan.Gap
	n, err := cfo.NextEuroFor(d, gap+E(500), now)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	share := map[string]float64{}
	for _, o := range n.Options {
		keys = append(keys, o.Key)
		share[o.Key] = o.Amount.Float()
	}
	if len(keys) < 4 || keys[0] != "buffer" || keys[1] != "pillar3" || keys[2] != "invest" || keys[3] != "loan:mortgage" {
		t.Fatalf("order %v", keys)
	}
	// The buffer's gap first, then €200 of 3rd-pillar refund room, then investing.
	if share["buffer"] != gap.Float() || share["pillar3"] != 200 || share["invest"] != 300 || share["loan:mortgage"] != 0 {
		t.Errorf("split %v", share)
	}
	if n.Options[2].To != "ibkr" || n.Options[1].To != "artea" {
		t.Errorf("destinations %+v", n.Options)
	}
}

// Milestones speak in dates: €50k then €75k liquid at this pace, the
// mortgage on its schedule, and FI.
func TestMilestonesProjectRoundFiguresAndPayoff(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	for m := 1; m <= 12; m++ {
		day := now.AddDate(0, -m, 0).Format("2006-01") + "-20"
		Tx(t, d, ledger.Tx{Date: day, Amount: E(5000), Category: "salary", AccountID: "swed"})
		Tx(t, d, ledger.Tx{Date: day, Amount: E(2000), Category: "food.groceries", AccountID: "swed"})
		Tx(t, d, ledger.Tx{Kind: "transfer", Date: day, Amount: E(1000), Category: "transfer.invest", AccountID: "swed", ToAccountID: "ibkr"})
	}
	Bal(t, d, "swed", "2026-10-14", 12000)
	Bal(t, d, "ibkr", "2026-10-14", 30000)
	Bal(t, d, "house", "2022-01-01", 300000)
	Bal(t, d, "mortgage", "2026-10-01", -200000)
	ms, err := cfo.Milestones(d, now)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]cfo.Milestone{}
	for _, m := range ms {
		keys[m.Key] = m
	}
	l50, l75 := keys["liquid:50000"], keys["liquid:75000"]
	if l50.Date == "" || l75.Date == "" || l50.Months >= l75.Months || l50.Months < 1 {
		t.Errorf("liquid milestones %+v %+v", l50, l75)
	}
	if keys["debt:mortgage"].Date == "" || keys["fi"].Title == "" {
		t.Errorf("payoff or FI missing: %+v", ms)
	}
}

// The emergency milestone is Home's emergency fund: after what leaves before
// payday, not all the cash there is. On 12 Dec 2026 the milestone said
// "done, 4.4 months" from gross cash while Home's fund was at 3.0.
func TestEmergencyMilestoneUsesTheFundAfterWhatLeavesBeforePayday(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	for m := 1; m <= 12; m++ {
		day := now.AddDate(0, -m, 0).Format("2006-01") + "-20"
		Tx(t, d, ledger.Tx{Date: day, Amount: E(4000), Category: "salary", AccountID: "swed"})
		Tx(t, d, ledger.Tx{Date: day, Amount: E(1000), Category: "utilities.electricity", AccountID: "swed"})
	}
	Bal(t, d, "swed", "2026-10-14", 3500)
	o, err := cfo.BuildOverview(d, now, 0)
	if err != nil || o.EmergencyPlan == nil {
		t.Fatalf("overview %v", err)
	}
	// Gross cash is over the target; the fund after the bill on the 20th isn't.
	if o.Emergency.AllCash < o.Emergency.Target || o.EmergencyPlan.Gap <= 0 {
		t.Fatalf("set-up: gross %v target %v, plan %+v", o.Emergency.AllCash, o.Emergency.Target, o.EmergencyPlan)
	}
	// The overview's own emergency figure says the same as the plan.
	if o.Emergency.Cash != o.EmergencyPlan.Available || o.Emergency.Months != o.EmergencyPlan.Months {
		t.Errorf("overview emergency %+v, plan %+v", o.Emergency, o.EmergencyPlan)
	}
	ms, err := cfo.Milestones(d, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.Key != "emergency" {
			continue
		}
		if m.Done || m.Current != o.EmergencyPlan.Available || m.Target != o.EmergencyPlan.Target {
			t.Fatalf("milestone %+v, Home's fund %+v", m, o.EmergencyPlan)
		}
		return
	}
	t.Fatalf("no emergency milestone: %+v", ms)
}
