package cfo_test

import (
	"testing"
	"time"

	"ft/internal/cfo"
	"ft/internal/ledger"
	"ft/internal/plan"
	. "ft/internal/testutil"
)

// The forecast kept on 10 November is judged once November is over: its
// month-end cash against the real one, by mode, as a forecast made during
// the month (0 months ahead). Months not over aren't judged, and a second
// sync the same day keeps nothing twice.
func TestTheForecastIsHeldToWhatHappened(t *testing.T) {
	d := DB(t)
	made := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	Bal(t, d, "swed", "2026-11-10", 5000)
	planLine(t, d, plan.Budget{Name: "Food", Kind: "spending", Categories: []string{"food"}, Amount: E(300)})
	if a, err := cfo.ForecastAccuracy(d, made); err != nil || len(a.Cash) != 0 || len(a.Notes) == 0 {
		t.Fatalf("before anything is kept: %+v %v", a, err)
	}
	for i := 0; i < 2; i++ {
		if err := cfo.SnapshotForecasts(d, made); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM forecast_snapshots WHERE date='2026-11-10'`).Scan(&n)
	if n != 12 { // 6 months × 2 modes
		t.Fatalf("%d rows kept, want 12", n)
	}
	var predicted int64
	d.QueryRow(`SELECT end_cash FROM forecast_snapshots WHERE mode='plan' AND month='2026-11'`).Scan(&predicted)

	// November ends with €4,200 in the bank.
	Tx(t, d, ledger.Tx{Date: "2026-11-20", Amount: E(800), Category: "food.groceries", AccountID: "swed"})
	Bal(t, d, "swed", "2026-11-30", 4200)
	a, err := cfo.ForecastAccuracy(d, time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if a.From != "2026-11-10" || len(a.Cash) != 2 {
		t.Fatalf("judged %+v", a)
	}
	p := a.Cash[0]
	want := (predicted - 420000)
	if p.Mode != "plan" || p.Ahead != 0 || p.N != 1 || int64(p.Bias) != want || int64(p.MAE) != max(want, -want) {
		t.Errorf("plan row %+v, want bias %v", p, want)
	}
	if a.Cash[1].Mode != "history" {
		t.Errorf("second row %+v", a.Cash[1])
	}
	if a.Left == nil || a.Left.N != 1 {
		t.Errorf("projected left not judged: %+v", a.Left)
	}
}
