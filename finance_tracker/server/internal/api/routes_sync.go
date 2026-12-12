package api

import (
	"encoding/json"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"ft/internal/cfo"
	"ft/internal/ledger"
	"ft/internal/market"
	"ft/internal/money"
	"ft/internal/wealth"
)

// BalanceChange is one account whose value a sync moved.
type BalanceChange struct {
	Account string      `json:"account"`
	Name    string      `json:"name"`
	From    money.Cents `json:"from"`
	To      money.Cents `json:"to"`
	Source  string      `json:"source"`
}

var cryptoTicker = regexp.MustCompile(`(?i)\b(btc|bitcoin)\b`)

// revalueCrypto prices each crypto account's latest quantity at today's
// quote and records today's value (source "market"). Once a day: an account
// already priced today — or given a figure by hand today — is left alone, so
// syncing every half hour doesn't keep rewriting it.
func revalueCrypto(s *Server, today string) []string {
	accts, err := ledger.ListAccounts(s.DB)
	if err != nil {
		return nil
	}
	book, err := wealth.LoadBook(s.DB)
	if err != nil {
		return nil
	}
	var notes []string
	for _, a := range accts {
		if a.Kind != "crypto" || a.Archived {
			continue
		}
		pt, ok := book.At(a.ID, today)
		if !ok || pt.Quantity == nil || *pt.Quantity <= 0 || (pt.Date == today && (pt.Source == "manual" || pt.Source == "market")) {
			continue
		}
		ticker := ""
		var det struct {
			Ticker string `json:"ticker"`
		}
		if json.Unmarshal(a.Details, &det) == nil && det.Ticker != "" {
			ticker = strings.ToUpper(det.Ticker)
		} else if cryptoTicker.MatchString(a.Name + " " + a.Institution) {
			ticker = "BTC-EUR"
		}
		if ticker == "" {
			continue
		}
		q, err := market.Fetch(ticker)
		if err != nil || q.Price <= 0 || (q.Currency != "" && !strings.EqualFold(q.Currency, "EUR")) {
			notes = append(notes, a.Name+": no EUR price for "+ticker)
			continue
		}
		price := money.FromFloat(q.Price)
		qty := *pt.Quantity
		if err := wealth.SetBalance(s.DB, a.ID, today, money.FromFloat(qty*q.Price), &qty, &price, "market"); err != nil {
			notes = append(notes, a.Name+": "+err.Error())
		}
	}
	return notes
}

// autoSyncEvery is how often opening the app syncs by itself. Banks allow
// only a few account reads a day, so a phone opened every few minutes must
// not ask each time.
const autoSyncEvery = 30 * time.Minute

// The one-tap sync: banks, Interactive Brokers and crypto prices, then which
// balances moved. Every source writes today's value only. {"auto":true} is
// the app opening: skipped when a sync ran within autoSyncEvery or one is
// running now.
func (s *Server) syncRoutes() {
	s.handle("POST /api/sync", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in struct {
			Auto bool `json:"auto"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Auto && time.Since(time.Unix(s.lastSync.Load(), 0)) < autoSyncEvery {
			return map[string]any{"skipped": true}, nil
		}
		if !s.syncMu.TryLock() {
			if in.Auto {
				return map[string]any{"skipped": true}, nil
			}
			return nil, &HTTPError{http.StatusConflict, "a sync is already running"}
		}
		defer s.syncMu.Unlock()
		s.lastSync.Store(time.Now().Unix())
		today := time.Now().Format("2006-01-02")
		latest := func() map[string]wealth.Point {
			out := map[string]wealth.Point{}
			if book, err := wealth.LoadBook(s.DB); err == nil {
				if accts, err := ledger.ListAccounts(s.DB); err == nil {
					for _, a := range accts {
						if pt, ok := book.At(a.ID, today); ok {
							out[a.ID] = pt
						}
					}
				}
			}
			return out
		}
		before := latest()
		out := map[string]any{}
		var problems []string

		if conns, err := s.Bank.Connections(); err == nil {
			active := false
			for i := range conns {
				if conns[i].Effective() == "authorized" {
					active = true
				}
			}
			if active {
				if res, err := s.Bank.SyncAll(r.Context(), psu(r), 0, 0); err != nil {
					problems = append(problems, "bank: "+err.Error())
				} else {
					out["bank"] = res
				}
			}
		}
		if s.IBKR != nil && s.IBKR.Connected() {
			if rep, err := s.IBKR.Sync(r.Context(), false); err != nil {
				problems = append(problems, "IBKR: "+err.Error())
			} else {
				out["ibkr"] = rep
			}
		}
		problems = append(problems, revalueCrypto(s, today)...)
		problems = append(problems, revalueHoldings(s, today)...)
		// Once a day: what the forecast says now, to judge it later — only
		// on fresh balances (a failed bank or IBKR read would keep yesterday's
		// cash for the whole day). Not a problem the owner can act on: logged.
		fresh := true
		for _, p := range problems {
			if strings.HasPrefix(p, "bank:") || strings.HasPrefix(p, "IBKR:") {
				fresh = false
			}
		}
		if fresh {
			if err := cfo.SnapshotForecasts(s.DB, time.Now()); err != nil {
				log.Printf("forecast snapshot: %v", err)
			}
		}

		names := map[string]string{}
		if accts, err := ledger.ListAccounts(s.DB); err == nil {
			for _, a := range accts {
				names[a.ID] = a.Name
			}
		}
		changes := []BalanceChange{}
		for id, now := range latest() {
			if was, ok := before[id]; !ok || was.Value != now.Value || was.Date != now.Date {
				changes = append(changes, BalanceChange{Account: id, Name: names[id], From: before[id].Value, To: now.Value, Source: now.Source})
			}
		}
		sort.Slice(changes, func(i, j int) bool { return changes[i].Name < changes[j].Name })
		out["balances"] = changes
		if problems == nil {
			problems = []string{}
		}
		out["problems"] = problems
		return out, nil
	})
}

// revalueHoldings carries a broker account with trades but no broker feed
// (Revolut Stocks, set by hand) forward by what its positions gained since
// its last real reading, as today's value (source "market"). A reading by
// hand today, a feed (IBKR, a bank) or one older than RevalueMaxAge leaves
// it alone; a later sync today updates the market value.
func revalueHoldings(s *Server, today string) []string {
	trades, err := wealth.ListTrades(s.DB)
	if err != nil {
		return []string{"broker values: " + err.Error()}
	}
	byAcct := map[string][]wealth.Trade{}
	for _, t := range trades {
		byAcct[t.AccountID] = append(byAcct[t.AccountID], t)
	}
	book, err := wealth.LoadBook(s.DB)
	if err != nil {
		return []string{"broker values: " + err.Error()}
	}
	now, _ := time.Parse("2006-01-02", today)
	history, toEUR := s.History, s.ToEUR
	if history == nil {
		history = market.History
	}
	if toEUR == nil {
		toEUR = wealth.LiveEUR()
	}
	var notes []string
	for id, a := range book.Accounts {
		if a.Kind != "brokerage" || a.Archived || len(byAcct[id]) == 0 {
			continue
		}
		series := book.Series(id)
		var anchor *wealth.Point
		for i := len(series) - 1; i >= 0; i-- {
			if series[i].Date <= today && series[i].Source != "market" {
				anchor = &series[i]
				break
			}
		}
		if anchor == nil || anchor.Source == "broker" || anchor.Source == "bank" || anchor.Date == today {
			continue
		}
		if at, err := time.Parse("2006-01-02", anchor.Date); err != nil || now.Sub(at) > wealth.RevalueMaxAge {
			continue
		}
		gain, ok := wealth.GainSince(byAcct[id], anchor.Date, today, func(tk string) ([]market.HistoryPoint, error) { return history(tk, "3mo") }, toEUR)
		if !ok {
			notes = append(notes, a.Name+": no prices to revalue it")
			continue
		}
		if err := wealth.SetBalance(s.DB, id, today, anchor.Value+gain, nil, nil, "market"); err != nil {
			notes = append(notes, a.Name+": "+err.Error())
		}
	}
	return notes
}
