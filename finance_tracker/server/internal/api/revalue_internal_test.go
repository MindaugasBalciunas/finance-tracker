package api

import (
	"testing"

	"ft/internal/ledger"
	"ft/internal/market"
	"ft/internal/money"
	. "ft/internal/testutil"
	"ft/internal/wealth"
)

// A broker account valued by hand is carried forward by its positions'
// prices on each sync — once, not again on every sync — while a transfer
// dated before the estimate still moves it, a feed or a reading by hand
// today is left alone, and the stale flag goes by the last real reading.
func TestSyncCarriesABrokerAccountForwardByPrice(t *testing.T) {
	d := DB(t)
	for _, a := range []ledger.Account{
		{ID: "rs", Name: "Revolut Stocks", Kind: "brokerage", Liquid: true},
		{ID: "rs2", Name: "Old reading", Kind: "brokerage", Liquid: true},
		{ID: "rs3", Name: "Too old", Kind: "brokerage", Liquid: true},
	} {
		if _, err := ledger.SaveAccount(d, a); err != nil {
			t.Fatal(err)
		}
	}
	trade := func(acct, date, tk string, sh, px float64) {
		tr := wealth.Trade{Date: date, AccountID: acct, Action: "buy", Ticker: tk, Shares: sh, Price: px, Currency: "USD"}
		if err := wealth.SaveTrade(d, &tr); err != nil {
			t.Fatal(err)
		}
	}
	trade("rs", "2026-11-02", "VNDA", 10, 100)
	trade("rs2", "2026-09-25", "VNDA", 5, 100)
	trade("rs2", "2026-09-25", "OKLO", 5, 100) // two tickers, fetched in parallel
	trade("rs3", "2026-08-01", "VNDA", 5, 100)
	trade("ibkr", "2026-11-02", "VNDA", 10, 100)
	Bal(t, d, "rs", "2026-12-08", 6000)
	Bal(t, d, "rs2", "2026-10-05", 2000)
	Bal(t, d, "rs3", "2026-08-10", 1000) // over 80 days: left as it is
	if err := wealth.SetBalance(d, "ibkr", "2026-12-10", money.FromFloat(9000), nil, nil, "broker"); err != nil {
		t.Fatal(err)
	}
	s := &Server{DB: d, ToEUR: func(v float64, _ string) float64 { return v },
		History: func(string, string) ([]market.HistoryPoint, error) {
			return []market.HistoryPoint{{Date: "2026-07-25", Close: 100}, {Date: "2026-09-20", Close: 100}, {Date: "2026-10-05", Close: 100}, {Date: "2026-12-08", Close: 110}, {Date: "2026-12-11", Close: 120}}, nil
		}}
	const today = "2026-12-11"
	value := func(acct string) wealth.Point {
		b, err := wealth.LoadBook(d)
		if err != nil {
			t.Fatal(err)
		}
		p, _ := b.At(acct, today)
		return p
	}
	for i := 0; i < 2; i++ { // a second sync the same day doesn't add again
		if notes := revalueHoldings(s, today); len(notes) != 0 {
			t.Fatalf("notes %v", notes)
		}
		if p := value("rs"); p.Value != money.FromFloat(6100) || p.Source != "market" || p.Date != today {
			t.Errorf("sync %d: rs %+v, want €6,100 market", i+1, p)
		}
	}
	if p := value("rs2"); p.Value != money.FromFloat(2200) {
		t.Errorf("two tickers: rs2 %+v, want €2,200", p)
	}
	if p := value("rs3"); p.Value != money.FromFloat(1000) || p.Source != "manual" {
		t.Errorf("an 80+ day old reading was carried: %+v", p)
	}
	if p := value("ibkr"); p.Value != money.FromFloat(9000) || p.Source != "broker" {
		t.Errorf("a broker feed was overwritten: %+v", p)
	}
	// The estimate doesn't make the account look freshly read.
	b, _ := wealth.LoadBook(d)
	if st := b.SnapshotAt(today, true).Stale; st["rs2"] != "2026-10-05" || st["rs"] != "" {
		t.Errorf("stale %v, want rs2 from 2026-10-05 only", st)
	}

	// €500 paid in, dated the day before the estimate: it lands on its day
	// (on the value then), the estimate after it goes, and the next sync
	// prices on from there: €6,500 + 10 × (120 − 110).
	ok, err := wealth.ApplyDelta(d, "rs", "2026-12-10", money.FromFloat(500))
	if err != nil || !ok {
		t.Fatalf("a transfer before the market value didn't move it: %v %v", ok, err)
	}
	if p := value("rs"); p.Value != money.FromFloat(6500) || p.Date != "2026-12-10" {
		t.Errorf("after the transfer %+v, want €6,500 on the 10th", p)
	}
	revalueHoldings(s, today)
	if p := value("rs"); p.Value != money.FromFloat(6600) || p.Source != "market" {
		t.Errorf("after the next sync %+v, want €6,600", p)
	}
	// A figure typed today is the truth for today.
	if err := wealth.SetBalance(d, "rs", today, money.FromFloat(7000), nil, nil, "manual"); err != nil {
		t.Fatal(err)
	}
	revalueHoldings(s, today)
	if p := value("rs"); p.Value != money.FromFloat(7000) || p.Source != "manual" {
		t.Errorf("today's reading by hand was overwritten: %+v", p)
	}
}
