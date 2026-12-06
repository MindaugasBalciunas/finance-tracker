package plan_test

import (
	"database/sql"
	"fmt"
	"testing"
	"time"

	"ft/internal/ledger"
	"ft/internal/money"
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

// Spec tests 1–3: utilities at a €208 base with the profile from the spec
// (its weights add to 11.99, so they are scaled to average 1.00): February
// ≈ €420, a summer month ≈ €96, the year exactly 12 × €208. A new base from
// November 2027 keeps the profile (December 2027 ≈ €230 × 1.44). A March
// 2027 override of €500 is March's amount as it is; April is back on the
// profile.
func TestASeasonalProfileShapesTheYear(t *testing.T) {
	d := DB(t)
	w := []float64{1.44, 2.02, 2.02, 0.75, 0.58, 0.46, 0.46, 0.46, 0.46, 0.63, 1.27, 1.44}
	season, err := plan.NormalizeSeason(w)
	if err != nil {
		t.Fatal(err)
	}
	u := plan.Budget{Name: "Utilities", Kind: "spending", Categories: []string{"utilities"}, Amount: E(208), Season: season}
	if err := plan.Save(d, &u, ""); err != nil {
		t.Fatal(err)
	}
	b, _ := plan.Get(d, u.ID)
	feb, jun := b.AmountFor("2027-02"), b.AmountFor("2027-06")
	if feb < E(420) || feb > E(421) || jun < E(95) || jun > E(96) {
		t.Errorf("feb %v jun %v", feb, jun)
	}
	var year money.Cents
	for m := 1; m <= 12; m++ {
		year += b.AmountFor(fmt.Sprintf("2027-%02d", m))
	}
	if diff := year - E(2496); diff < -6 || diff > 6 { // within a few cents of rounding
		t.Errorf("year %v", year)
	}
	b.Amount = E(230)
	if err := plan.Save(d, &b, "2027-11"); err != nil {
		t.Fatal(err)
	}
	if err := plan.SaveOverride(d, b.ID, "2027-03", E(500)); err != nil {
		t.Fatal(err)
	}
	b, _ = plan.Get(d, u.ID)
	if dec := b.AmountFor("2027-12"); dec != money.FromFloat(230*season[11]) {
		t.Errorf("december 2027 %v", dec)
	}
	if mar, apr := b.AmountFor("2027-03"), b.AmountFor("2027-04"); mar != E(500) || apr != money.FromFloat(208*season[3]) {
		t.Errorf("march %v april %v", mar, apr)
	}
	if b.Amount != E(230) || b.BaseFor("2027-03") != E(208) {
		t.Errorf("base %v / %v: an override isn't the base", b.Amount, b.BaseFor("2027-03"))
	}
	// Saving the line again keeps the override and the profile.
	b.Name = "Utilities & heating"
	if err := plan.Save(d, &b, "2027-11"); err != nil {
		t.Fatal(err)
	}
	b, _ = plan.Get(d, u.ID)
	if b.AmountFor("2027-03") != E(500) || b.Season == nil {
		t.Errorf("override or profile lost on save: %v %v", b.AmountFor("2027-03"), b.Season)
	}
	// A fund puts its flat base aside whatever the season; its limit is
	// what it holds.
	now := time.Date(2027, 2, 10, 12, 0, 0, 0, time.UTC)
	b.Fund, b.StartMonth = true, "2027-01"
	plan.Save(d, &b, "2027-11")
	all, _ := plan.List(d, false)
	l := lineOf(plan.Compute(all, nil, "2027-02", now, plan.LoadSettings(d)), b.ID)
	if l.FundState == nil || l.FundState.Contribution != E(208) || l.FundState.Available != E(416) {
		t.Errorf("fund %+v", l.FundState)
	}
	if _, err := plan.NormalizeSeason([]float64{1, 2}); err == nil {
		t.Error("11 months short accepted")
	}
}

// Spec test 4: two years with winters twice the rest — the weights average
// 1.00, January to March come out above 1.5 — and a one-off above the
// line's 90th percentile, a trip and a planned one-off's payment don't move
// them. On fewer than 18 months, weights are pulled toward 1.00.
func TestSuggestSeasonReadsTheLinesPast(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	b := plan.Budget{ID: 1, Name: "Utilities", Kind: "spending", Categories: []string{"utilities"}, Amount: E(200)}
	var txs []ledger.Tx
	id := int64(0)
	add := func(date string, amt float64, tags ...string) {
		id++
		txs = append(txs, ledger.Tx{ID: id, Date: date, Kind: "expense", Amount: E(amt), Category: "utilities.heating", Tags: tags})
	}
	for y := 2024; y <= 2026; y++ {
		for m := 1; m <= 12; m++ {
			date := fmt.Sprintf("%d-%02d-10", y, m)
			if date >= "2026-12" || date < "2024-12" {
				continue
			}
			amt := 100.0
			if m <= 3 {
				amt = 200
			}
			add(date, amt)
		}
	}
	add("2025-07-20", 2000)                  // a one-off: above the 90th percentile
	add("2025-08-05", 500, "trip:rome-2025") // a trip
	add("2026-06-15", 600)                   // paid a planned one-off
	exclude := map[int64]bool{id: true}
	s := plan.SuggestSeason(b, nil, txs, exclude, now)
	var sum float64
	for _, x := range s.Weights {
		sum += x
	}
	if sum < 11.9 || sum > 12.1 || s.MonthsUsed != 24 {
		t.Fatalf("weights %v (sum %v), months %d", s.Weights, sum, s.MonthsUsed)
	}
	for m := 0; m < 3; m++ {
		if s.Weights[m] <= 1.5 {
			t.Errorf("winter month %d weight %v", m+1, s.Weights[m])
		}
	}
	if s.Weights[6] != s.Weights[4] || s.Weights[7] != s.Weights[4] || s.Weights[5] != s.Weights[4] {
		t.Errorf("summer months moved by one-offs: %v", s.Weights)
	}
	// Twelve months only: the same season, pulled halfway to even.
	short := plan.SuggestSeason(b, nil, txs, exclude, time.Date(2025, 12, 5, 0, 0, 0, 0, time.UTC))
	if short.MonthsUsed != 12 || short.Weights[0] >= s.Weights[0] || short.Weights[0] <= 1 {
		t.Errorf("short history %v (%d months)", short.Weights, short.MonthsUsed)
	}
}

// A month can hold both a new base from it on and its own exception, set
// in either order; a fund or a yearly line takes no exception.
func TestABaseStepAndAnOverrideShareAMonth(t *testing.T) {
	d := DB(t)
	u := saveLine(t, d, plan.Budget{Name: "Utilities", Kind: "spending", Categories: []string{"utilities"}, Amount: E(200)})
	u.Amount = E(250)
	if err := plan.Save(d, &u, "2026-12"); err != nil {
		t.Fatal(err)
	}
	if err := plan.SaveOverride(d, u.ID, "2026-12", E(400)); err != nil {
		t.Fatal(err)
	}
	b, _ := plan.Get(d, u.ID)
	if b.AmountFor("2026-12") != E(400) || b.AmountFor("2027-01") != E(250) || b.Amount != E(250) {
		t.Fatalf("dec %v jan %v base %v", b.AmountFor("2026-12"), b.AmountFor("2027-01"), b.Amount)
	}
	// The other order: an exception first, then a new base from that month.
	if err := plan.SaveOverride(d, u.ID, "2027-03", E(500)); err != nil {
		t.Fatal(err)
	}
	b.Amount = E(300)
	plan.Save(d, &b, "2027-03")
	b, _ = plan.Get(d, u.ID)
	if b.AmountFor("2027-03") != E(500) || b.AmountFor("2027-04") != E(300) {
		t.Errorf("mar %v apr %v", b.AmountFor("2027-03"), b.AmountFor("2027-04"))
	}
	fund := saveLine(t, d, plan.Budget{Name: "Travel", Kind: "spending", Categories: []string{"travel"}, Fund: true, Amount: E(650)})
	yearly := saveLine(t, d, plan.Budget{Name: "Car", Kind: "spending", Categories: []string{"transport"}, Period: "yearly", Amount: E(1200)})
	for _, id := range []int64{fund.ID, yearly.ID} {
		if err := plan.SaveOverride(d, id, "2027-01", E(1)); err == nil {
			t.Errorf("line %d took a one-month amount", id)
		}
		one := 1.0
		if _, err := plan.Patch(d, plan.BudgetPatch{ID: id, Amount: &one, FromMonth: "2027-01", Override: true}, time.Now()); err == nil {
			t.Errorf("patch: line %d took a one-month amount", id)
		}
	}
}

// K1: Dating has €680 in December and €250 from April. Setting December
// to €250 is a change (December has €680), not "the same as the latest
// step"; setting March to what March already has changes nothing — least
// of all April's step.
func TestAnAmountChangeIsJudgedAgainstItsOwnMonth(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	b := saveLine(t, d, plan.Budget{Name: "Dating", Kind: "spending", Categories: []string{"dating"}, Amount: E(200)})
	for _, s := range []plan.Step{{FromMonth: "2026-12", Amount: E(680)}, {FromMonth: "2027-01", Amount: E(250)}, {FromMonth: "2027-03", Amount: E(400)}, {FromMonth: "2027-04", Amount: E(250)}} {
		b.Amount = s.Amount
		plan.Save(d, &b, s.FromMonth)
	}
	amt := 250.0
	got, err := plan.Patch(d, plan.BudgetPatch{ID: b.ID, Amount: &amt, FromMonth: "2026-12"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.AmountFor("2026-12") != E(250) {
		t.Errorf("december still %v", got.AmountFor("2026-12"))
	}
	same := 400.0
	got, _ = plan.Patch(d, plan.BudgetPatch{ID: b.ID, Amount: &same, FromMonth: "2027-03"}, now)
	if got.AmountFor("2027-03") != E(400) || got.AmountFor("2027-04") != E(250) || got.Amount != E(250) {
		t.Errorf("march %v april %v base %v", got.AmountFor("2027-03"), got.AmountFor("2027-04"), got.Amount)
	}
	// A rename alone leaves every step as it is.
	name := "Dates"
	got, _ = plan.Patch(d, plan.BudgetPatch{ID: b.ID, Name: &name}, now)
	if got.AmountFor("2026-12") != E(250) || got.AmountFor("2027-03") != E(400) || got.AmountFor("2027-04") != E(250) {
		t.Errorf("rename moved amounts: %+v", got.Steps)
	}
}

// K6: four gifts in 24 months is no season — January ×0 and December
// ×3.72 came out of it. The suggestion says so and keeps months even.
func TestSparseSpendingSuggestsNoSeason(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	b := plan.Budget{ID: 1, Name: "Gifts", Kind: "spending", Categories: []string{"gifts"}, Amount: E(80)}
	var txs []ledger.Tx
	for i, date := range []string{"2025-03-10", "2025-12-12", "2026-06-01", "2026-12-01"} {
		txs = append(txs, ledger.Tx{ID: int64(i + 1), Date: date, Kind: "expense", Amount: E(120), Category: "gifts"})
	}
	s := plan.SuggestSeason(b, nil, txs, nil, now)
	if s.Enough || s.Weights[0] != 1 || s.Weights[11] != 1 {
		t.Errorf("sparse: %+v", s)
	}
}

// K6, the other rule: spending in most months but nothing in five calendar
// months of the year is events, not a season.
func TestMostlyEmptyMonthsSuggestNoSeason(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	b := plan.Budget{ID: 1, Name: "Gifts", Kind: "spending", Categories: []string{"gifts"}, Amount: E(80)}
	var txs []ledger.Tx
	id := int64(0)
	for _, y := range []int{2025, 2026} {
		for _, m := range []int{3, 5, 6, 9, 11, 12, 2} {
			date := fmt.Sprintf("%d-%02d-10", y, m)
			if date >= "2026-12" || date < "2024-12" {
				continue
			}
			id++
			txs = append(txs, ledger.Tx{ID: id, Date: date, Kind: "expense", Amount: E(60), Category: "gifts"})
		}
	}
	if s := plan.SuggestSeason(b, nil, txs, nil, now); s.Enough {
		t.Errorf("five empty calendar months read as a season: %+v", s)
	}
}

// K1 on the default path: no from_month means this month, judged against
// this month's amount; a brand-new line takes its amount as it is.
func TestAnAmountChangeWithoutAMonthStartsThisMonth(t *testing.T) {
	d := DB(t)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	amt := 300.0
	name, kind := "Food", "spending"
	cats := []string{"food"}
	nb, err := plan.Patch(d, plan.BudgetPatch{Name: &name, Kind: &kind, Categories: &cats, Amount: &amt}, now)
	if err != nil || nb.AmountFor("2020-01") != E(300) {
		t.Fatalf("new line %+v %v", nb, err)
	}
	b := nb
	b.Amount = E(450)
	plan.Save(d, &b, "2026-12")
	b.Amount = E(300)
	plan.Save(d, &b, "2027-01")
	got, _ := plan.Patch(d, plan.BudgetPatch{ID: b.ID, Amount: &amt}, now) // December to €300
	if got.AmountFor("2026-12") != E(300) || got.AmountFor("2026-11") != E(300) {
		t.Errorf("dec %v nov %v", got.AmountFor("2026-12"), got.AmountFor("2026-11"))
	}
}
