package plan_test

import (
	"database/sql"
	"testing"
	"time"

	"ft/internal/ledger"
	"ft/internal/plan"
	. "ft/internal/testutil"
)

func saveLine(t *testing.T, d *sql.DB, b plan.Budget) plan.Budget {
	t.Helper()
	if err := plan.Save(d, &b, ""); err != nil {
		t.Fatal(err)
	}
	return b
}

func lineOf(r *plan.Report, id int64) plan.Line {
	for _, l := range r.Lines {
		if l.ID == id {
			return l
		}
	}
	return plan.Line{}
}

// Spec test 5: dating at €250 with Kristina's €430 Christmas present planned
// in December has a €680 December limit; the month's spending plan rises by
// the €430 (so what is left unallocated drops by it) and left to spend —
// income less commitments and what is spent — doesn't move. January is back
// at €250. A skipped item gives the limit back.
func TestAPlannedOneOffRaisesItsLinesLimitThatMonth(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	st := plan.LoadSettings(d)
	st.IncomeMode, st.ManualIncome = "manual", E(5000)
	plan.SaveSettings(d, st)
	dating := saveLine(t, d, plan.Budget{Name: "Dating", Kind: "spending", Categories: []string{"dating"}, Amount: E(250)})
	all, _ := plan.List(d, false)
	before := plan.Compute(all, nil, "2026-12", now, st)
	gift := plan.PlannedItem{LineID: dating.ID, Date: "2026-12-20", Amount: E(430), Label: "Christmas present for Kristina", Recurrence: "yearly"}
	if err := plan.SavePlanned(d, &gift); err != nil {
		t.Fatal(err)
	}
	all, _ = plan.List(d, false)
	r := plan.Compute(all, nil, "2026-12", now, st)
	l := lineOf(r, dating.ID)
	if l.Budgeted != E(680) || l.Remaining != E(680) || l.Amount != E(250) || len(l.Planned) != 1 {
		t.Fatalf("december line %+v", l)
	}
	if r.SpendingPlanned != before.SpendingPlanned+E(430) || r.SafeToSpend != before.SafeToSpend {
		t.Errorf("spending planned %v→%v, safe to spend %v→%v", before.SpendingPlanned, r.SpendingPlanned, before.SafeToSpend, r.SafeToSpend)
	}
	if jan := lineOf(plan.Compute(all, nil, "2027-01", now, st), dating.ID); jan.Budgeted != E(250) {
		t.Errorf("january %v", jan.Budgeted)
	}
	if err := plan.SetPlannedStatus(d, gift.ID, "skipped"); err != nil {
		t.Fatal(err)
	}
	all, _ = plan.List(d, false)
	if l := lineOf(plan.Compute(all, nil, "2026-12", now, st), dating.ID); l.Budgeted != E(250) {
		t.Errorf("skipped still counts: %v", l.Budgeted)
	}
	bad := []plan.PlannedItem{
		{LineID: dating.ID, Date: "2026-12-20", Amount: 0, Label: "x"},
		{LineID: dating.ID, Date: "20.12.2026", Amount: E(1), Label: "x"},
		{LineID: 999, Date: "2026-12", Amount: E(1), Label: "x"},
		{LineID: dating.ID, Date: "2026-12", Amount: E(1), Label: " "},
	}
	for _, b := range bad {
		if err := plan.SavePlanned(d, &b); err == nil {
			t.Errorf("accepted %+v", b)
		}
	}
}

// Spec tests 6 and 7: Novaturas' €1,526 balance tagged with the trip is a
// sure match for the planned €1,526; confirmed, it counts at what was paid.
// The car service planned at €525 that cost €769 comes back next October at
// €769. A payment on another line, or far from the date, is no candidate.
func TestPlannedOneOffsMatchTheirPayments(t *testing.T) {
	d := DB(t)
	travel := saveLine(t, d, plan.Budget{Name: "Travel", Kind: "spending", Categories: []string{"travel"}, Fund: true, StartMonth: "2026-11", Amount: E(650)})
	transport := saveLine(t, d, plan.Budget{Name: "Transport", Kind: "spending", Categories: []string{"transport"}, Fund: true, StartMonth: "2026-01", Amount: E(160)})
	trip := plan.PlannedItem{LineID: travel.ID, Date: "2027-01-12", Amount: E(1526), Label: "Novaturas balance", Tags: []string{"trip:italy-ski-2027"}}
	service := plan.PlannedItem{LineID: transport.ID, Date: "2026-10-14", Amount: E(525), Label: "RAV4 service", Merchant: "Toyota", Recurrence: "yearly"}
	for _, p := range []*plan.PlannedItem{&trip, &service} {
		if err := plan.SavePlanned(d, p); err != nil {
			t.Fatal(err)
		}
	}
	paid := Tx(t, d, ledger.Tx{Date: "2027-01-10", Amount: E(1526), Category: "travel", Merchant: "Novaturas", Tags: []string{"trip:italy-ski-2027"}, AccountID: "swed"})
	Tx(t, d, ledger.Tx{Date: "2027-01-11", Amount: E(1500), Category: "food.restaurants", Tags: []string{"trip:italy-ski-2027"}, AccountID: "swed"}) // another line
	Tx(t, d, ledger.Tx{Date: "2026-05-01", Amount: E(1526), Category: "travel", Tags: []string{"trip:italy-ski-2027"}, AccountID: "swed"})           // too early
	serviced := Tx(t, d, ledger.Tx{Date: "2026-10-20", Amount: E(769), Category: "transport.car", Merchant: "Toyota Vilnius", AccountID: "swed"})

	all, _ := plan.List(d, true)
	lines := map[int64]plan.Budget{}
	var items []plan.PlannedItem
	for _, b := range all {
		lines[b.ID] = b
		items = append(items, b.PlannedItems...)
	}
	txs, _ := ledger.All(d, ledger.Filter{})
	cands := plan.Candidates(items, lines, txs)
	by := map[int64]plan.Candidate{}
	for _, c := range cands {
		by[c.ItemID] = c
	}
	if c := by[trip.ID]; !c.Sure || len(c.TxIDs) != 1 || c.TxIDs[0] != paid.ID {
		t.Errorf("trip candidate %+v", c)
	}
	// €769 against €525 is 46% over: no candidate — the owner confirms it
	// by hand.
	if c, ok := by[service.ID]; ok {
		t.Errorf("service matched beyond 30%%: %+v", c)
	}
	m, err := plan.Match(d, trip.ID, []int64{paid.ID})
	if err != nil || m.Status != "matched" || m.Actual != E(1526) {
		t.Fatalf("match %+v %v", m, err)
	}
	if _, err := plan.Match(d, service.ID, []int64{serviced.ID}); err != nil {
		t.Fatal(err)
	}
	all2, _ := plan.ListPlanned(d)
	var next *plan.PlannedItem
	for i := range all2 {
		if all2[i].Label == "RAV4 service" && all2[i].Date == "2027-10-14" {
			next = &all2[i]
		}
	}
	if next == nil || next.Amount != E(769) || next.Status != "planned" || next.Recurrence != "yearly" {
		t.Fatalf("next year's service %+v", next)
	}
	// Matching again doesn't add a second one.
	plan.SetPlannedStatus(d, service.ID, "planned")
	plan.Match(d, service.ID, []int64{serviced.ID})
	all3, _ := plan.ListPlanned(d)
	if len(all3) != len(all2) {
		t.Errorf("a second next-year item: %d → %d", len(all2), len(all3))
	}
	// A matched item is no longer a candidate, and its payment can't be
	// offered for another.
	all, _ = plan.List(d, true)
	items = nil
	for _, b := range all {
		items = append(items, b.PlannedItems...)
	}
	for _, c := range plan.Candidates(items, lines, txs) {
		if c.ItemID == trip.ID || c.ItemID == service.ID {
			t.Errorf("matched item offered again: %+v", c)
		}
	}
	if _, err := plan.Match(d, trip.ID, nil); err == nil {
		t.Error("a match needs payments")
	}
}

// A fund's planned one-offs ahead: what it must add a month to have them
// by the last one's date. Travel holds €1,050 (Nov €400 + Dec €650) against
// €1,526 in January: €476 more by then, within the €650 Travel adds.
func TestAFundSaysWhatItsPlannedOneOffsNeed(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	travel := plan.Budget{Name: "Travel", Kind: "spending", Categories: []string{"travel"}, Fund: true, StartMonth: "2026-11", Amount: E(400)}
	plan.Save(d, &travel, "")
	travel.Amount = E(650)
	plan.Save(d, &travel, "2026-12")
	p := plan.PlannedItem{LineID: travel.ID, Date: "2027-01-12", Amount: E(1526), Label: "Novaturas balance"}
	if err := plan.SavePlanned(d, &p); err != nil {
		t.Fatal(err)
	}
	all, _ := plan.List(d, false)
	l := lineOf(plan.Compute(all, nil, "2026-12", now, plan.LoadSettings(d)), travel.ID)
	if l.FundNeed == nil || l.FundNeed.Upcoming != E(1526) || l.FundNeed.By != "2027-01" || l.FundNeed.PerMonth != E(476) || l.FundNeed.Short {
		t.Fatalf("fund need %+v", l.FundNeed)
	}
	// The fund's limit isn't raised: the one-off is spent from it.
	if l.FundState.Contribution != E(650) {
		t.Errorf("contribution %v", l.FundState.Contribution)
	}
	// Twice as much planned: €3,052 − €1,050 = €2,002 in one month is more
	// than the €650 Travel adds.
	p2 := plan.PlannedItem{LineID: travel.ID, Date: "2027-01-20", Amount: E(1526), Label: "Second trip"}
	plan.SavePlanned(d, &p2)
	all, _ = plan.List(d, false)
	if l := lineOf(plan.Compute(all, nil, "2026-12", now, plan.LoadSettings(d)), travel.ID); !l.FundNeed.Short || l.FundNeed.PerMonth != E(2002) {
		t.Errorf("short fund %+v", l.FundNeed)
	}
	// Deleting the line deletes its planned items.
	plan.Delete(d, travel.ID)
	if left, _ := plan.ListPlanned(d); len(left) != 0 {
		t.Errorf("items outlived their line: %+v", left)
	}
}

// An item that names no shop or tag is matched strictly: a €106 gift two
// weeks before the sister's €100 present is no candidate; a €98 one two days
// before is.
func TestAnUnnamedPlannedItemMatchesStrictly(t *testing.T) {
	d := DB(t)
	gifts := saveLine(t, d, plan.Budget{Name: "Gifts", Kind: "spending", Categories: []string{"gifts"}, Amount: E(80)})
	sister := plan.PlannedItem{LineID: gifts.ID, Date: "2026-12-20", Amount: E(100), Label: "Sister"}
	if err := plan.SavePlanned(d, &sister); err != nil {
		t.Fatal(err)
	}
	Tx(t, d, ledger.Tx{Date: "2026-12-05", Amount: E(105.94), Category: "gifts", Merchant: "BabyCity", AccountID: "swed"})
	all, _ := plan.List(d, true)
	lines := map[int64]plan.Budget{gifts.ID: all[0]}
	txs, _ := ledger.All(d, ledger.Filter{})
	if c := plan.Candidates(all[0].PlannedItems, lines, txs); len(c) != 0 {
		t.Fatalf("a payment two weeks early offered: %+v", c)
	}
	near := Tx(t, d, ledger.Tx{Date: "2026-12-18", Amount: E(98), Category: "gifts", Merchant: "Pigu", AccountID: "swed"})
	Tx(t, d, ledger.Tx{Date: "2026-12-19", Amount: E(91), Category: "gifts", Merchant: "Ermitažas", AccountID: "swed"})
	txs, _ = ledger.All(d, ledger.Filter{})
	c := plan.Candidates(all[0].PlannedItems, lines, txs)
	if len(c) != 1 || len(c[0].TxIDs) != 1 || c[0].TxIDs[0] != near.ID {
		t.Fatalf("near payment %+v", c)
	}
}

// One payment pays one item, on the item's line: a repeated id counts once,
// a payment already confirmed for another item or on another line is
// refused, and two look-alike items aren't both offered the same payment.
// A present bought on 28 November for a planned 20 December counts in
// November.
func TestAPaymentPaysOnePlannedItemInTheMonthItWasPaid(t *testing.T) {
	d := DB(t)
	gifts := saveLine(t, d, plan.Budget{Name: "Gifts", Kind: "spending", Categories: []string{"gifts"}, Amount: E(80)})
	a := plan.PlannedItem{LineID: gifts.ID, Date: "2026-12-20", Amount: E(100), Label: "Sister"}
	b := plan.PlannedItem{LineID: gifts.ID, Date: "2026-12-21", Amount: E(100), Label: "Brother"}
	for _, p := range []*plan.PlannedItem{&a, &b} {
		if err := plan.SavePlanned(d, p); err != nil {
			t.Fatal(err)
		}
	}
	one := Tx(t, d, ledger.Tx{Date: "2026-12-19", Amount: E(98), Category: "gifts", AccountID: "swed"})
	food := Tx(t, d, ledger.Tx{Date: "2026-12-19", Amount: E(100), Category: "food", AccountID: "swed"})
	all, _ := plan.List(d, true)
	txs, _ := ledger.All(d, ledger.Filter{})
	if c := plan.Candidates(all[0].PlannedItems, map[int64]plan.Budget{gifts.ID: all[0]}, txs); len(c) != 1 {
		t.Errorf("one payment offered %d times: %+v", len(c), c)
	}
	if _, err := plan.Match(d, a.ID, []int64{food.ID}); err == nil {
		t.Error("a payment on another line matched")
	}
	m, err := plan.Match(d, a.ID, []int64{one.ID, one.ID})
	if err != nil || m.Actual != E(98) {
		t.Fatalf("repeated id: %+v %v", m, err)
	}
	if _, err := plan.Match(d, b.ID, []int64{one.ID}); err == nil {
		t.Error("a payment matched to a second item")
	}

	early := plan.PlannedItem{LineID: gifts.ID, Date: "2026-12-20", Amount: E(430), Label: "Christmas present", Merchant: "Pigu"}
	plan.SavePlanned(d, &early)
	bought := Tx(t, d, ledger.Tx{Date: "2026-11-28", Amount: E(430), Category: "gifts", Merchant: "Pigu.lt", AccountID: "swed"})
	m, err = plan.Match(d, early.ID, []int64{bought.ID})
	if err != nil || m.Date != "2026-11-28" {
		t.Fatalf("moved to %q: %v", m.Date, err)
	}
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	all, _ = plan.List(d, false)
	st := plan.LoadSettings(d)
	if nov := lineOf(plan.Compute(all, nil, "2026-11", now, st), gifts.ID); nov.Budgeted != E(80+430) {
		t.Errorf("november limit %v", nov.Budgeted)
	}
}

// A trip's balance tagged like everything else on the trip: the payment
// closest to it is offered, not the flights and the taxi summed in with it.
// A deposit and the rest make one item when no single payment does.
func TestATaggedItemIsMatchedToItsOwnPayments(t *testing.T) {
	d := DB(t)
	travel := saveLine(t, d, plan.Budget{Name: "Travel", Kind: "spending", Categories: []string{"travel"}, Amount: E(650)})
	bal := plan.PlannedItem{LineID: travel.ID, Date: "2027-01-12", Amount: E(1526), Label: "Novaturas balance", Tags: []string{"trip:ski"}}
	plan.SavePlanned(d, &bal)
	paid := Tx(t, d, ledger.Tx{Date: "2027-01-10", Amount: E(1526), Category: "travel", Tags: []string{"trip:ski"}, AccountID: "swed"})
	Tx(t, d, ledger.Tx{Date: "2027-01-05", Amount: E(420), Category: "travel", Tags: []string{"trip:ski"}, AccountID: "swed"})
	Tx(t, d, ledger.Tx{Date: "2027-01-06", Amount: E(40), Category: "travel", Tags: []string{"trip:ski"}, AccountID: "swed"})
	cands := func() []plan.Candidate {
		all, _ := plan.List(d, true)
		txs, _ := ledger.All(d, ledger.Filter{})
		return plan.Candidates(all[0].PlannedItems, map[int64]plan.Budget{travel.ID: all[0]}, txs)
	}
	if c := cands(); len(c) != 1 || len(c[0].TxIDs) != 1 || c[0].TxIDs[0] != paid.ID || !c[0].Sure {
		t.Fatalf("balance %+v", c)
	}
	// Paid in two parts instead.
	d2 := DB(t)
	travel2 := saveLine(t, d2, plan.Budget{Name: "Travel", Kind: "spending", Categories: []string{"travel"}, Amount: E(650)})
	bal2 := plan.PlannedItem{LineID: travel2.ID, Date: "2027-01-12", Amount: E(1526), Label: "Novaturas balance", Tags: []string{"trip:ski"}}
	plan.SavePlanned(d2, &bal2)
	x := Tx(t, d2, ledger.Tx{Date: "2026-12-20", Amount: E(500), Category: "travel", Tags: []string{"trip:ski"}, AccountID: "swed"})
	y := Tx(t, d2, ledger.Tx{Date: "2027-01-10", Amount: E(1026), Category: "travel", Tags: []string{"trip:ski"}, AccountID: "swed"})
	Tx(t, d2, ledger.Tx{Date: "2027-01-06", Amount: E(40), Category: "travel", Tags: []string{"trip:ski"}, AccountID: "swed"})
	all, _ := plan.List(d2, true)
	txs, _ := ledger.All(d2, ledger.Filter{})
	c := plan.Candidates(all[0].PlannedItems, map[int64]plan.Budget{travel2.ID: all[0]}, txs)
	if len(c) != 1 || len(c[0].TxIDs) != 2 || c[0].Total != E(1526) || (c[0].TxIDs[0] != x.ID && c[0].TxIDs[1] != x.ID) || (c[0].TxIDs[0] != y.ID && c[0].TxIDs[1] != y.ID) {
		t.Fatalf("two parts %+v", c)
	}
}
