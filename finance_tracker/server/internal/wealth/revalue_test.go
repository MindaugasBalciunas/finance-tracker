package wealth_test

import (
	"errors"
	"testing"

	"ft/internal/market"
	"ft/internal/money"
	"ft/internal/wealth"
)

// A broker account read by hand on 8 December moves with its positions:
// shares held then, shares bought after, and what a sale after it made.
// Cash accounting gives the same: X + 1,100 then; X − 560 + 472 + 11 × 120
// today, so +€132.
func TestGainSinceFollowsThePositionsAfterTheLastReading(t *testing.T) {
	trades := []wealth.Trade{
		{Date: "2026-11-02", Action: "buy", Ticker: "VNDA", Shares: 10, Price: 100, Currency: "USD"},
		{Date: "2026-12-09", Action: "buy", Ticker: "VNDA", Shares: 5, Price: 112, Currency: "USD"},
		{Date: "2026-12-10", Action: "sell", Ticker: "VNDA", Shares: 4, Price: 118, Currency: "USD"},
	}
	prices := func(string) ([]market.HistoryPoint, error) {
		return []market.HistoryPoint{{Date: "2026-11-02", Close: 100}, {Date: "2026-12-08", Close: 110}, {Date: "2026-12-09", Close: 112}, {Date: "2026-12-10", Close: 118}, {Date: "2026-12-11", Close: 120}}, nil
	}
	same := func(v float64, _ string) float64 { return v }
	g, ok := wealth.GainSince(trades, "2026-12-08", "2026-12-11", prices, same)
	if !ok || g != money.FromFloat(132) {
		t.Errorf("gain %v ok %v, want €132", g, ok)
	}
	// Only what happened since the reading counts: from the 10th it is the
	// 11 shares' €2 each.
	if g, _ := wealth.GainSince(trades, "2026-12-10", "2026-12-11", prices, same); g != money.FromFloat(22) {
		t.Errorf("gain from the 10th %v, want €22", g)
	}
	// FX: the gain in EUR.
	if g, _ := wealth.GainSince(trades, "2026-12-08", "2026-12-11", prices, func(v float64, _ string) float64 { return v / 2 }); g != money.FromFloat(66) {
		t.Errorf("in EUR %v, want €66", g)
	}
	// No prices at all: leave the account alone.
	if _, ok := wealth.GainSince(trades, "2026-12-08", "2026-12-11", func(string) ([]market.HistoryPoint, error) { return nil, errors.New("offline") }, same); ok {
		t.Error("no prices still revalued")
	}
	// No close at or before the reading while shares were held: the start
	// value would be a guess (the whole gain since buying), so no.
	late := func(string) ([]market.HistoryPoint, error) {
		return []market.HistoryPoint{{Date: "2026-12-10", Close: 118}, {Date: "2026-12-11", Close: 120}}, nil
	}
	if _, ok := wealth.GainSince(trades, "2026-11-20", "2026-12-11", late, same); ok {
		t.Error("revalued from a price after the reading")
	}
	if _, ok := wealth.GainSince(trades, "2026-12-11", "2026-12-11", prices, same); ok {
		t.Error("a reading from today needs nothing")
	}
}
