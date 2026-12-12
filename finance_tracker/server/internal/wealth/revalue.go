package wealth

import (
	"sort"
	"sync/atomic"
	"time"

	"ft/internal/market"
	"ft/internal/money"
)

// RevalueMaxAge is how old a broker account's last reading may be and still
// be carried forward by price moves: beyond it the daily closes are gone
// (Yahoo gives weekly ones) and the guess would drift, so the account shows
// as stale instead.
const RevalueMaxAge = 80 * 24 * time.Hour

// GainSince is what an account's positions gained between its last
// reading (from) and today, in EUR: the unrealised gain's change plus
// what sales after it realised. That is what moved its value — buying
// with cash already in the account doesn't, and money paid in moves the
// balance through its transfer. Revolut Stocks was €6,592 by hand on 8
// December while its shares were worth about €7,086. FX at today's rates
// on both days, as the portfolio history does. ok is false when no ticker
// has prices (the account is left as it is).
func GainSince(trades []Trade, from, today string, prices PriceHistory, toEUR func(float64, string) float64) (money.Cents, bool) {
	if len(trades) == 0 || from >= today {
		return 0, false
	}
	// A point on or before `from`: start the replay a little earlier.
	start := from
	if t, err := time.Parse("2006-01-02", from); err == nil {
		start = t.AddDate(0, 0, -10).Format("2006-01-02")
	}
	// Only tickers that matter: held at the reading or traded since. One
	// sold out before it adds nothing but a Yahoo call.
	held := map[string]float64{}
	var use []Trade
	for _, t := range trades {
		if t.Date <= from {
			if t.Action == "buy" {
				held[t.Ticker] += t.Shares
			} else {
				held[t.Ticker] -= t.Shares
			}
		}
	}
	heldAtFrom := false
	for _, t := range trades {
		if held[t.Ticker] > 1e-6 || t.Date > from {
			use = append(use, t)
		}
		if held[t.Ticker] > 1e-6 {
			heldAtFrom = true
		}
	}
	if len(use) == 0 {
		return 0, false
	}
	var priced atomic.Bool // PortfolioHistory fetches tickers in parallel
	wrapped := func(tk string) ([]market.HistoryPoint, error) {
		h, err := prices(tk)
		if err == nil && len(h) > 0 {
			priced.Store(true)
		}
		return h, err
	}
	pts := PortfolioHistory(use, start, today, wrapped, toEUR)
	if !priced.Load() || len(pts) == 0 {
		return 0, false
	}
	// No close at or before the reading while shares were held: the start
	// value would be a guess (the whole gain since buying) — leave it.
	if heldAtFrom && pts[0].Date > from {
		return 0, false
	}
	trades = use
	at := func(d string) PerfPoint {
		i := sort.Search(len(pts), func(i int) bool { return pts[i].Date > d })
		if i == 0 {
			return PerfPoint{Date: d} // nothing held yet then
		}
		return pts[i-1]
	}
	a, b := at(from), at(today)
	gain := (b.Value - b.Cost) - (a.Value - a.Cost) + realised(trades, from, today, toEUR)
	return money.FromFloat(gain), true
}

// realised is the gain sales in (from, to] made over their average cost.
func realised(trades []Trade, from, to string, toEUR func(float64, string) float64) float64 {
	ts := append([]Trade(nil), trades...)
	sort.SliceStable(ts, func(i, j int) bool { return ts[i].Date < ts[j].Date })
	type pos struct{ shares, cost float64 }
	held := map[string]*pos{}
	var out float64
	for _, t := range ts {
		if t.Date > to {
			break
		}
		p := held[t.Ticker]
		if p == nil {
			p = &pos{}
			held[t.Ticker] = p
		}
		if t.Action == "buy" {
			p.shares += t.Shares
			p.cost += t.Shares * t.Price
			continue
		}
		if p.shares <= 0 {
			continue
		}
		sold := min(t.Shares, p.shares)
		avg := p.cost / p.shares
		if t.Date > from {
			out += toEUR(sold*(t.Price-avg), t.Currency)
		}
		p.cost -= sold * avg
		p.shares -= sold
		if p.shares < 1e-6 {
			p.shares, p.cost = 0, 0
		}
	}
	return out
}
