package api_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ft/internal/api"
	"ft/internal/auth"
	"ft/internal/ledger"
	"ft/internal/market"
	"ft/internal/money"
	. "ft/internal/testutil"
	"ft/internal/wealth"
)

type client struct {
	t    *testing.T
	base string
	http *http.Client
	hdr  map[string]string
}

func newServer(t *testing.T) (*api.Server, *client) {
	d := DB(t)
	s := api.New(d, filepath.Join(t.TempDir(), "finance-v2.db"), "test")
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return s, &client{t: t, base: srv.URL + "/api", http: &http.Client{Jar: jar}, hdr: map[string]string{}}
}

func (c *client) with(k, v string) *client {
	h := map[string]string{}
	for a, b := range c.hdr {
		h[a] = b
	}
	h[k] = v
	jar, _ := cookiejar.New(nil)
	return &client{t: c.t, base: c.base, http: &http.Client{Jar: jar}, hdr: h}
}

func (c *client) do(method, path string, body any) (int, []byte) {
	c.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, c.base+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range c.hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

func (c *client) ok(method, path string, body any, into any) {
	c.t.Helper()
	code, out := c.do(method, path, body)
	if code != 200 {
		c.t.Fatalf("%s %s → %d %s", method, path, code, out)
	}
	if into != nil {
		if err := json.Unmarshal(out, into); err != nil {
			c.t.Fatalf("%s %s: %v %s", method, path, err, out)
		}
	}
}

func TestAuthBoundaries(t *testing.T) {
	market.HICPFetch = func() ([]byte, error) { return nil, errors.New("offline in tests") }
	s, c := newServer(t)
	a := &auth.Service{DB: s.DB}
	a.SetupPin("", "1234")
	ro, _ := a.MintToken(false)
	rw, _ := a.MintToken(true)
	Tx(t, s.DB, ledger.Tx{Date: "2026-09-01", Amount: E(10), Category: "food", AccountID: "swed"})

	if code, _ := c.do("GET", "/health", nil); code != 200 {
		t.Fatal("health is exempt")
	}
	if code, _ := c.do("GET", "/overview", nil); code != 401 {
		t.Fatal("locked without a session")
	}
	for _, p := range [][2]string{{"POST", "/usage"}, {"GET", "/usage/events"}, {"GET", "/balances/table"}, {"GET", "/portfolio/history"}} {
		if code, _ := c.do(p[0], p[1], map[string]any{"events": []any{}}); code != 401 {
			t.Errorf("%s %s without a session: %d", p[0], p[1], code)
		}
	}
	if code, _ := c.do("POST", "/auth/pin/login", map[string]string{"pin": "0000"}); code != 401 {
		t.Fatal("wrong PIN")
	}
	c.ok("POST", "/auth/pin/login", map[string]string{"pin": "1234"}, nil)
	c.ok("GET", "/overview", nil, nil)

	tokRO := c.with("Authorization", "Bearer "+ro)
	tokRW := c.with("Authorization", "Bearer "+rw)
	s.Daily = fakeDaily
	bad := c.with("Authorization", "Bearer ftk_forged")
	checks := []struct {
		name   string
		c      *client
		method string
		path   string
		body   any
		want   int
	}{
		{"ro reads data", tokRO, "GET", "/transactions", nil, 200},
		{"ro reads inbox", tokRO, "GET", "/bank/inbox", nil, 200},
		{"ro cannot read AI settings", tokRO, "GET", "/ai/settings", nil, 403},
		{"ro cannot read bank settings", tokRO, "GET", "/bank/settings", nil, 403},
		{"ro cannot export", tokRO, "GET", "/export/backup.json", nil, 403},
		{"ro cannot write", tokRO, "POST", "/rules", map[string]any{"pattern": "x", "add_tags": []string{"y"}}, 403},
		{"rw edits a transaction", tokRW, "PUT", "/transactions/1", map[string]any{"date": "2026-09-01", "amount": 11, "category": "food", "account_id": "swed"}, 200},
		{"rw cannot mark a payment recurring", tokRW, "PUT", "/transactions/1/recurring", map[string]any{"create": true}, 403},
		{"ro reads what a payment is", tokRO, "GET", "/transactions/1/recurring", nil, 200},
		{"rw creates a transaction", tokRW, "POST", "/transactions", map[string]any{"date": "2026-09-02", "amount": 5, "category": "food", "account_id": "swed"}, 200},
		{"rw adds a rule", tokRW, "POST", "/rules", map[string]any{"pattern": "x", "add_tags": []string{"y"}}, 200},
		{"rw manages planned one-offs", tokRW, "DELETE", "/planned-items/999", nil, 200},
		{"rw planning a one-off reaches validation", tokRW, "POST", "/planned-items", map[string]any{"line_id": 999, "date": "2027-01", "amount": 10, "label": "x"}, 400},
		{"rw confirms a planned one-off's payments", tokRW, "POST", "/planned-items/999/match", map[string]any{"tx_ids": []int{1}}, 400},
		{"rw skips a planned one-off", tokRW, "POST", "/planned-items/999/status", map[string]any{"status": "skipped"}, 400},
		{"rw cannot bulk delete", tokRW, "POST", "/transactions/bulk", map[string]any{"ids": []int{1}, "delete": true}, 403},
		{"rw cannot accept bank rows", tokRW, "POST", "/bank/inbox/commit", map[string]any{"ids": []int{1}}, 403},
		{"rw cannot change AI settings", tokRW, "PUT", "/ai/settings", map[string]any{"model": "x"}, 403},
		{"rw cannot restore", tokRW, "POST", "/import/backup?confirm=replace", map[string]any{}, 403},
		{"ro reads the dip plan", tokRO, "GET", "/market/dips?brief=1", nil, 200},
		{"ro reads the bets plan", tokRO, "GET", "/market/dips?plan=bets&brief=1", nil, 200},
		{"rw cannot change the dip plan", tokRW, "PUT", "/market/dips/settings", map[string]any{"funds": []any{}}, 403},
		// Routes added in 2.1–2.4 stay outside every token's scope.
		{"ro reads recurring", tokRO, "GET", "/insights/recurring", nil, 200},
		// IBKR: the live read views only (409 here: not connected), never the connection itself.
		{"ro reads IBKR live views", tokRO, "GET", "/ibkr/live?what=summary", nil, 409},
		{"ro runs a forecast what-if (computes only)", tokRO, "GET", "/forecast?scenario=" + url.QueryEscape(`{"everyday_pct":-10}`), nil, 200},
		{"ro what-if out of range", tokRO, "GET", "/forecast?scenario=" + url.QueryEscape(`{"everyday_pct":-95}`), nil, 400},
		{"ro what-if not JSON", tokRO, "GET", "/forecast?scenario=nope", nil, 400},
		{"ro cannot clear trip dates", tokRO, "DELETE", "/trips/dates?tag=trip:x", nil, 403},
		{"ro cannot set trip dates", tokRO, "PUT", "/trips/dates", map[string]any{"tag": "trip:x", "start": "2026-06-01", "end": "2026-06-05"}, 403},
		{"rw sets trip dates", tokRW, "PUT", "/trips/dates", map[string]any{"tag": "trip:x", "start": "2026-06-01", "end": "2026-06-05"}, 200},
		{"rw clears trip dates", tokRW, "DELETE", "/trips/dates?tag=trip:x", nil, 200},
		{"rw cannot change a trip's dates by another path", tokRW, "PUT", "/trips/dates/x", map[string]any{}, 403},
		{"rw cannot move a trip to history", tokRW, "PUT", "/trips/history", map[string]any{"tag": "trip:x", "done": true}, 403},
		{"ro cannot read the IBKR connection", tokRO, "GET", "/ibkr", nil, 403},
		{"rw cannot sync IBKR", tokRW, "POST", "/ibkr/sync", nil, 403},
		// Connected AI apps are managed in the app only.
		{"ro cannot list connections", tokRO, "GET", "/oauth/grants", nil, 403},
		{"rw cannot approve a connection", tokRW, "POST", "/oauth/approve", map[string]any{"allow": true}, 403},
		{"ro reads the forecast", tokRO, "GET", "/forecast", nil, 200},
		{"ro reads the forecast from the past year", tokRO, "GET", "/forecast?mode=history", nil, 200},
		{"ro reads plan and history side by side", tokRO, "GET", "/forecast?mode=both&scenario=" + url.QueryEscape(`{"everyday_pct":-10}`), nil, 200},
		{"an unknown forecast mode is refused", tokRO, "GET", "/forecast?mode=guess", nil, 400},
		{"ro reads planned one-offs", tokRO, "GET", "/planned-items", nil, 200},
		{"ro can't plan a one-off", tokRO, "POST", "/planned-items", map[string]any{"line_id": 1, "date": "2027-01", "amount": 10, "label": "x"}, 403},
		{"ro can't confirm a match", tokRO, "POST", "/planned-items/1/match", map[string]any{"tx_ids": []int{1}}, 403},
		{"ro runs the stress test", tokRO, "GET", "/wealth/stress?brief=1", nil, 200},
		{"ro runs its own crisis (computes only)", tokRO, "GET", "/wealth/stress?shock=" + url.QueryEscape(`{"income_pct":-100,"months":3}`), nil, 200},
		{"ro crisis out of range", tokRO, "GET", "/wealth/stress?shock=" + url.QueryEscape(`{"income_pct":-150}`), nil, 400},
		{"POST crises stay session-only", tokRW, "POST", "/wealth/stress", map[string]any{"one_off": 1000}, 403},
		{"ro cannot reach a path under the stress test", tokRO, "GET", "/wealth/stress/x", nil, 403},
		{"ro reads the tax estimate", tokRO, "GET", "/tax", nil, 200},
		{"rw cannot change tax answers", tokRW, "PUT", "/tax/settings", map[string]any{"pillar3_before_2025": true}, 403},
		{"rw cannot change investment targets", tokRW, "PUT", "/portfolio/settings", map[string]any{"core": []string{"X"}}, 403},
		{"POST what-ifs stay session-only (tokens compute them with GET)", tokRW, "POST", "/forecast", map[string]any{"gross": 9000}, 403},
		{"ro cannot read prefs", tokRO, "GET", "/prefs", nil, 403},
		{"rw cannot change prefs", tokRW, "PUT", "/prefs", map[string]any{"liquid_only": true}, 403},
		// Managing the plan is open to read-write tokens (2.28.3); only the
		// partial-update routes, never the full replace.
		{"rw adds recurring", tokRW, "POST", "/recurring", map[string]any{"merchant": "x", "amount": 5}, 200},
		{"rw creates a budget line", tokRW, "PATCH", "/budgets", map[string]any{"name": "Food", "kind": "spending", "categories": []string{"food"}, "amount": 300}, 200},
		{"rw patches plan settings", tokRW, "PATCH", "/plan/settings", map[string]any{"emergency_months": 4}, 200},
		{"rw remembers", tokRW, "POST", "/ai/remember", map[string]any{"note": "Keeps VWCE as core"}, 200},
		{"rw cannot replace plan settings", tokRW, "PUT", "/plan/settings", map[string]any{}, 403},
		// Planning tools (2.58): reads for every token; of the writes only
		// logging a decision is open, to read-write tokens.
		{"ro reads the payday runbook", tokRO, "GET", "/plan/payday", nil, 200},
		{"ro reads where the next euro goes", tokRO, "GET", "/plan/next-euro?amount=750", nil, 200},
		{"next euro rejects a negative sum", tokRO, "GET", "/plan/next-euro?amount=-5", nil, 400},
		{"ro reads lifestyle creep", tokRO, "GET", "/insights/creep", nil, 200},
		{"ro reads price creep", tokRO, "GET", "/insights/prices", nil, 200},
		{"ro reads habits", tokRO, "GET", "/insights/habits?months=6", nil, 200},
		// Merchants (2.60): a read view under /insights, like the breakdown.
		{"ro reads merchant insights", tokRO, "GET", "/insights/merchants?preset=ytd", nil, 200},
		{"merchant insights reject a reversed window", tokRO, "GET", "/insights/merchants?from=2026-10-01&to=2026-09-01", nil, 400},
		{"ro reads the decision journal", tokRO, "GET", "/plan/decisions", nil, 200},
		{"ro reads a purchase's impact", tokRO, "GET", "/plan/decisions/impact?amount=300", nil, 200},
		{"impact needs a price", tokRO, "GET", "/plan/decisions/impact?amount=0", nil, 400},
		{"ro cannot log a decision", tokRO, "POST", "/plan/decisions", map[string]any{"title": "Bike", "amount": 400}, 403},
		{"rw logs a decision", tokRW, "POST", "/plan/decisions", map[string]any{"title": "Bike", "amount": 400}, 200},
		{"rw cannot decide for the owner", tokRW, "PUT", "/plan/decisions/1", map[string]any{"title": "Bike", "amount": 400, "status": "bought"}, 403},
		{"rw cannot delete a decision", tokRW, "DELETE", "/plan/decisions/1", nil, 403},
		{"rw cannot log by another path", tokRW, "POST", "/plan/decisions/1", map[string]any{}, 403},
		{"rw cannot put a decision on the wish list", tokRW, "POST", "/plan/decisions/1/save-for", nil, 403},
		{"ro reads ownership costs", tokRO, "GET", "/wealth/ownership", nil, 200},
		{"rw cannot change ownership figures", tokRW, "PUT", "/wealth/ownership/house", map[string]any{"rent": 900}, 403},
		{"session saves for it on the wish list", c, "POST", "/plan/decisions/1/save-for", nil, 200},
		{"a decision on the wish list follows its goal", c, "PUT", "/plan/decisions/1", map[string]any{"title": "Bike", "amount": 400, "status": "bought"}, 400},
		{"session sets ownership figures", c, "PUT", "/wealth/ownership/house", map[string]any{"rent": 900}, 200},
		{"ownership only for property and vehicles", c, "PUT", "/wealth/ownership/swed", map[string]any{"rent": 900}, 400},
		// Milestones, fees, FI plan, subscriptions, calendar (2.59): reads for
		// tokens; the owner's own figures and verdicts are session-only.
		{"ro reads milestones", tokRO, "GET", "/wealth/milestones", nil, 200},
		{"ro reads the FI plan", tokRO, "GET", "/wealth/fi-plan", nil, 200},
		{"ro reads fees (no live prices)", tokRO, "GET", "/wealth/fees?live=0", nil, 200},
		{"ro reads subscriptions", tokRO, "GET", "/plan/subscriptions", nil, 200},
		{"ro reads the cash calendar", tokRO, "GET", "/plan/calendar?days=30", nil, 200},
		{"rw cannot set a fund's fee", tokRW, "PUT", "/wealth/fees/ibkr", map[string]any{"ter": 0.2}, 403},
		{"rw cannot mark a subscription", tokRW, "PUT", "/plan/subscriptions", map[string]any{"key": "x|y", "verdict": "keep"}, 403},
		{"ro cannot read logos (they fetch outside)", tokRO, "GET", "/logos", nil, 403},
		{"session sets a fund's fee", c, "PUT", "/wealth/fees/artea", map[string]any{"ter": 1.2}, 200},
		{"a fee out of range is refused", c, "PUT", "/wealth/fees/artea", map[string]any{"ter": 12}, 400},
		{"session marks a subscription", c, "PUT", "/plan/subscriptions", map[string]any{"key": "netflix|subscriptions.media", "verdict": "cancel", "cancel_by": "2026-11-30"}, 200},
		{"session reads the logo index", c, "GET", "/logos", nil, 200},
		{"no logo from an unlisted host, and no fetch", c, "GET", "/logos/192.168.1.1", nil, 404},
		{"rw cannot upload a logo", tokRW, "PUT", "/logos/custom", map[string]any{"merchant": "VMI", "data": "AA=="}, 403},
		{"a logo must be an image", c, "PUT", "/logos/custom", map[string]any{"merchant": "VMI", "data": "PGh0bWw+"}, 400},
		{"session uploads a logo", c, "PUT", "/logos/custom", map[string]any{"merchant": "VMI", "data": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="}, 200},
		{"session reads its upload", c, "GET", "/logos/custom-vmi", nil, 200},
		{"rw cannot remove a logo", tokRW, "DELETE", "/logos/custom/vmi", nil, 403},
		{"rw cannot replace a budget line", tokRW, "POST", "/budgets", map[string]any{"name": "x"}, 403},
		{"rw cannot replace the memory", tokRW, "PUT", "/ai/notes", map[string]any{"content": ""}, 403},
		{"ro cannot patch budgets", tokRO, "PATCH", "/budgets", map[string]any{"name": "x"}, 403},
		{"rw cannot hide accounts", tokRW, "PUT", "/accounts/swed", map[string]any{"name": "Swedbank", "kind": "checking", "archived": true}, 403},
		{"rw cannot set balances", tokRW, "POST", "/balances", map[string]any{"date": "2026-09-01", "values": []any{}}, 403},
		{"ro cannot download the AI export", tokRO, "GET", "/export/ai.zip", nil, 403},
		{"rw cannot run AI assist", tokRW, "POST", "/ai/assist", map[string]any{"text": "x"}, 403},
		{"ro reads the balance table (same data as /balances)", tokRO, "GET", "/balances/table?page=1", nil, 200},
		{"ro reads portfolio history (same data as /portfolio)", tokRO, "GET", "/portfolio/history?range=1y", nil, 200},
		{"ro reads the usage summary (for layout advice)", tokRO, "GET", "/usage/summary", nil, 200},
		{"ro reads the raw usage log", tokRO, "GET", "/usage/events?days=7&limit=5", nil, 200},
		{"ro cannot read a usage sub-path", tokRO, "GET", "/usage/events/x", nil, 403},
		{"rw cannot clear usage", tokRW, "DELETE", "/usage", nil, 403},
		{"rw cannot write usage analytics", tokRW, "POST", "/usage", map[string]any{"events": []any{}}, 403},
		{"forged token", bad, "GET", "/transactions", nil, 401},
		{"token in X-API-Token (behind basic auth)", c.with("X-API-Token", ro).with("Authorization", "Basic dTpw"), "GET", "/overview", nil, 200},
	}
	for _, ck := range checks {
		if code, out := ck.c.do(ck.method, ck.path, ck.body); code != ck.want {
			t.Errorf("%s: %d, want %d %s", ck.name, code, ck.want, out)
		}
	}
	// The documented exception: the wish-list goal saved for decision 1, bought
	// through a read-write token, carries the decision with it.
	var goalID int64
	s.DB.QueryRow(`SELECT goal_id FROM decisions WHERE id=1`).Scan(&goalID)
	if code, out := tokRW.do("PUT", fmt.Sprintf("/goals/%d", goalID), map[string]any{"name": "Bike", "target": 400, "status": "bought", "done_on": "2026-10-30"}); code != 200 {
		t.Fatalf("rw marking a goal bought: %d %s", code, out)
	}
	var status string
	s.DB.QueryRow(`SELECT status FROM decisions WHERE id=1`).Scan(&status)
	if goalID == 0 || status != "bought" {
		t.Errorf("goal %d bought through a token, decision is %q", goalID, status)
	}
	// Changing the lock needs an unlocked session, not a token.
	if code, _ := tokRW.do("POST", "/auth/pin/disable", map[string]string{"pin": "1234"}); code != 401 {
		t.Error("token disabled the lock")
	}
	c.ok("POST", "/auth/logout", nil, nil)
	if code, _ := c.do("GET", "/overview", nil); code != 401 {
		t.Error("logout")
	}
}

func TestCrossSiteWritesBlocked(t *testing.T) {
	_, c := newServer(t)
	evil := c.with("Sec-Fetch-Site", "cross-site")
	if code, _ := evil.do("POST", "/transactions/bulk", map[string]any{"ids": []int{1}, "delete": true}); code != 403 {
		t.Fatal("cross-site write accepted")
	}
	if code, _ := evil.do("GET", "/health", nil); code != 200 {
		t.Fatal("cross-site reads are not CSRF")
	}
	// A beacon from another site can't plant usage events or clear them.
	if code, _ := evil.do("POST", "/usage", map[string]any{"events": []any{map[string]any{"kind": "view", "path": "/"}}}); code != 403 {
		t.Fatal("cross-site usage write accepted")
	}
	if code, _ := evil.do("DELETE", "/usage", nil); code != 403 {
		t.Fatal("cross-site usage clear accepted")
	}
	same := c.with("Sec-Fetch-Site", "same-origin")
	if code, _ := same.do("POST", "/tags/rename", map[string]string{"from": "a", "to": "b"}); code != 200 {
		t.Fatal("same-origin write refused")
	}
	if code, _ := same.do("POST", "/usage", map[string]any{"events": []any{map[string]any{"kind": "view", "path": "/"}}}); code != 200 {
		t.Fatal("same-origin usage beacon refused")
	}
	if code, _ := c.do("POST", "/rules", bytes.Repeat([]byte("x"), 3<<20)); code == 200 {
		t.Fatal("oversized body accepted")
	}
}

func TestTransactionLifecycleMovesCashBalance(t *testing.T) {
	s, c := newServer(t)
	Bal(t, s.DB, "cash", "2026-10-01", 100)
	r := ledger.Rule{Pattern: "caffeine", SetCategory: "food.coffee", AddTags: []string{"work"}, Enabled: true}
	ledger.SaveRule(s.DB, &r)

	var created struct {
		Transaction ledger.Tx `json:"transaction"`
		Moved       []string  `json:"balances_moved"`
	}
	c.ok("POST", "/transactions", map[string]any{"date": "2026-10-03", "amount": 4.5, "kind": "expense", "merchant": "Caffeine", "account_id": "cash", "auto_fill": true}, &created)
	if created.Transaction.Category != "food.coffee" || created.Transaction.Tags[0] != "work" || len(created.Moved) != 1 {
		t.Fatalf("%+v", created)
	}
	cash := func() float64 {
		var accts []struct {
			ID      string   `json:"id"`
			Balance *float64 `json:"balance"`
		}
		c.ok("GET", "/accounts", nil, &accts)
		for _, a := range accts {
			if a.ID == "cash" {
				return *a.Balance
			}
		}
		return -1
	}
	if cash() != 95.5 {
		t.Fatal(cash())
	}
	id := created.Transaction.ID
	c.ok("PUT", "/transactions/"+itoa(id), map[string]any{"date": "2026-10-03", "amount": 10, "category": "food.coffee", "account_id": "cash"}, nil)
	if cash() != 90 {
		t.Fatal("update re-applies the delta", cash())
	}
	c.ok("DELETE", "/transactions/"+itoa(id), nil, nil)
	if cash() != 100 {
		t.Fatal("delete reverses it", cash())
	}
	// The house is never a paying account.
	if code, out := c.do("POST", "/transactions", map[string]any{"date": "2026-10-03", "amount": 4, "category": "food", "account_id": "house"}); code != 400 || !strings.Contains(string(out), "valued") {
		t.Fatal(code, string(out))
	}
	// Suggest without saving.
	var sug struct {
		Suggestion ledger.Tx `json:"suggestion"`
	}
	c.ok("POST", "/transactions/suggest", map[string]any{"kind": "expense", "note": "CAFFEINE VILNIUS"}, &sug)
	if sug.Suggestion.Category != "food.coffee" {
		t.Fatal(sug)
	}
}

func TestDeletingABankRowReturnsItToTheInbox(t *testing.T) {
	s, c := newServer(t)
	tx := Tx(t, s.DB, ledger.Tx{Date: "2026-09-01", Amount: E(9), Category: "food", AccountID: "swed", ExternalID: "eb:1:x", Source: "bank"})
	s.DB.Exec(`INSERT INTO bank_inbox(external_id,date,kind,amount,state,imported_tx_id,first_seen_at,last_seen_at) VALUES('eb:1:x','2026-09-01','expense',900,'imported',?,'x','x')`, tx.ID)
	c.ok("DELETE", "/transactions/"+itoa(tx.ID), nil, nil)
	var rows []map[string]any
	c.ok("GET", "/bank/inbox", nil, &rows)
	if len(rows) != 1 {
		t.Fatal("deleted bank row should be back for review", rows)
	}
}

// Bulk edits move balances and the inbox exactly as one-by-one edits do:
// bulk-deleting cash expenses used to leave the cash balance short.
func TestBulkEditsMoveBalancesAndInbox(t *testing.T) {
	s, c := newServer(t)
	Bal(t, s.DB, "cash", "2026-09-01", 100)
	var created struct {
		Transaction ledger.Tx `json:"transaction"`
	}
	ids := []int64{}
	for _, amt := range []float64{10, 15} {
		c.ok("POST", "/transactions", map[string]any{"date": "2026-09-05", "amount": amt, "category": "food.groceries", "account_id": "cash"}, &created)
		ids = append(ids, created.Transaction.ID)
	}
	cash := func() float64 {
		var accts []struct {
			ID      string  `json:"id"`
			Balance float64 `json:"balance"`
		}
		c.ok("GET", "/accounts", nil, &accts)
		for _, a := range accts {
			if a.ID == "cash" {
				return a.Balance
			}
		}
		return -1
	}
	if got := cash(); got != 75 {
		t.Fatalf("after two expenses: %v", got)
	}
	c.ok("POST", "/transactions/bulk", map[string]any{"ids": ids[:1], "set_category": "side_income"}, nil)
	if got := cash(); got != 95 {
		t.Fatalf("expense re-filed as income: %v", got)
	}
	bank := Tx(t, s.DB, ledger.Tx{Date: "2026-09-01", Amount: E(9), Category: "food", AccountID: "swed", ExternalID: "eb:1:y", Source: "bank"})
	s.DB.Exec(`INSERT INTO bank_inbox(external_id,date,kind,amount,state,imported_tx_id,first_seen_at,last_seen_at) VALUES('eb:1:y','2026-09-01','expense',900,'imported',?,'x','x')`, bank.ID)
	c.ok("POST", "/transactions/bulk", map[string]any{"ids": append(ids, bank.ID), "delete": true}, nil)
	if got := cash(); got != 100 {
		t.Fatalf("after bulk delete: %v", got)
	}
	var rows []map[string]any
	c.ok("GET", "/bank/inbox", nil, &rows)
	if len(rows) != 1 {
		t.Fatal("bulk-deleted bank row should be back for review", rows)
	}
}

func TestBulkSplitOwed(t *testing.T) {
	s, c := newServer(t)
	a := Tx(t, s.DB, ledger.Tx{Date: "2026-09-01", Amount: E(100), Category: "food.groceries", AccountID: "swed", Tags: []string{"old"}})
	b := Tx(t, s.DB, ledger.Tx{Date: "2026-09-02", Amount: E(10), Category: "food.groceries", AccountID: "swed"})
	c.ok("POST", "/transactions/bulk", map[string]any{"ids": []int64{a.ID, b.ID}, "set_category": "food.restaurants", "add_tags": []string{"kristina"}, "remove_tags": []string{"old"}}, nil)
	got, _ := ledger.Get(s.DB, a.ID)
	if got.Category != "food.restaurants" || strings.Join(got.Tags, ",") != "kristina" {
		t.Fatal(got)
	}
	c.ok("POST", "/transactions/"+itoa(a.ID)+"/split", map[string]any{"parts": []map[string]any{{"amount": 40, "category": "food.restaurants", "owed_by": "Tomas"}}}, nil)
	var owed map[string]float64
	c.ok("GET", "/owed", nil, &owed)
	if owed["tomas"] != 40 {
		t.Fatal(owed)
	}
	c.ok("POST", "/transactions", map[string]any{"date": "2026-09-05", "amount": 40, "category": "refunds", "account_id": "swed", "tags": []string{"owed:tomas"}}, nil)
	c.ok("GET", "/owed", nil, &owed)
	if owed["tomas"] != 0 {
		t.Fatal("repayment clears what is owed", owed)
	}
	var detail struct {
		Parts []ledger.Tx `json:"parts"`
	}
	c.ok("GET", "/transactions/"+itoa(a.ID), nil, &detail)
	if len(detail.Parts) != 1 {
		t.Fatal(detail)
	}
	c.ok("POST", "/transactions/"+itoa(a.ID)+"/unsplit", nil, nil)
	c.ok("POST", "/transactions/bulk", map[string]any{"ids": []int64{b.ID}, "delete": true}, nil)
	var list ledger.ListResult
	c.ok("GET", "/transactions?period=all", nil, &list)
	if list.Total != 2 {
		t.Fatal(list.Total)
	}
}

func TestWealthPlanInsightsEndpoints(t *testing.T) {
	s, c := newServer(t)
	Bal(t, s.DB, "house", "2025-12-01", 410000)
	Bal(t, s.DB, "mortgage", "2026-09-17", -262596.03)
	for m := 1; m <= 9; m++ {
		d := "2026-0" + string(rune('0'+m)) + "-15"
		Tx(t, s.DB, ledger.Tx{Date: d, Amount: E(5000), Category: "salary", AccountID: "swed"})
		Tx(t, s.DB, ledger.Tx{Date: d, Amount: E(400), Category: "food.groceries", Merchant: "Lidl", AccountID: "swed"})
		Tx(t, s.DB, ledger.Tx{Date: d, Amount: E(500), Category: "transfer.debt", AccountID: "seb", ToAccountID: "mortgage"})
	}
	c.ok("POST", "/balances", map[string]any{"date": "2026-10-01", "values": []map[string]any{
		{"account_id": "swed", "value": 2000}, {"account_id": "btc_m", "quantity": 0.01, "price": 60000}, {"account_id": "mortgage", "value": 262000},
	}}, nil)
	var nw struct {
		NetWorth  float64            `json:"net_worth"`
		ByAccount map[string]float64 `json:"by_account"`
	}
	c.ok("GET", "/networth?date=2026-10-02", nil, &nw)
	if nw.ByAccount["btc_m"] != 600 || nw.ByAccount["mortgage"] != -262000 || nw.NetWorth != 2000+600+410000-262000 {
		t.Fatalf("%+v", nw)
	}
	var hist []map[string]any
	c.ok("GET", "/networth/history?from=2026-01-01&accounts=1", nil, &hist)
	if len(hist) < 9 {
		t.Fatal(len(hist))
	}
	var loans []map[string]any
	c.ok("GET", "/loans", nil, &loans)
	if len(loans) != 1 {
		t.Fatal(loans)
	}

	var b map[string]any
	c.ok("POST", "/budgets", map[string]any{"name": "Food", "kind": "spending", "categories": []string{"food"}, "amount": 300}, &b)
	c.ok("PUT", "/budgets/"+itoa(int64(b["id"].(float64))), map[string]any{"name": "Food", "kind": "spending", "categories": []string{"food"}, "amount": 450, "from_month": "2026-09"}, nil)
	var rep struct {
		Lines []struct {
			Name   string  `json:"name"`
			Amount float64 `json:"amount"`
			Spent  float64 `json:"spent"`
		} `json:"lines"`
		IncomeBase float64 `json:"income_base"`
	}
	c.ok("GET", "/plan?month=2026-08", nil, &rep)
	if rep.Lines[0].Amount != 300 || rep.Lines[0].Spent != 400 {
		t.Fatalf("history keeps the old amount: %+v", rep.Lines)
	}
	c.ok("GET", "/plan?month=2026-09", nil, &rep)
	if rep.Lines[0].Amount != 450 {
		t.Fatal(rep.Lines)
	}
	c.ok("PUT", "/plan/settings", map[string]any{"income_mode": "manual", "manual_income": 5050}, nil)
	c.ok("GET", "/plan", nil, &rep)
	if rep.IncomeBase != 5050 {
		t.Fatal("this month uses the setting:", rep.IncomeBase)
	}
	// A finished month with its salary booked keeps the income that came in.
	c.ok("GET", "/plan?month=2026-09", nil, &rep)
	if rep.IncomeBase != 5000 {
		t.Fatal("history uses actual income:", rep.IncomeBase)
	}

	for _, p := range []string{"/overview", "/insights/cashflow?granularity=year", "/insights/breakdown?preset=ytd", "/insights/trends?months=12",
		"/insights/trends?parent=food", "/insights/recurring", "/insights/fi", "/insights/review?year=2026", "/trips", "/categories", "/tags", "/merchants",
		"/rules", "/budgets", "/trades", "/portfolio?live=0", "/bank/connections", "/bank/settings", "/ai/settings", "/ai/context", "/ai/notes", "/auth/status", "/backups"} {
		if code, out := c.do("GET", p, nil); code != 200 {
			t.Errorf("GET %s → %d %s", p, code, out)
		}
	}
	var cf []struct {
		Period    string  `json:"period"`
		Principal float64 `json:"principal"`
		Invested  float64 `json:"invested"`
	}
	c.ok("GET", "/insights/cashflow?granularity=year", nil, &cf)
	if cf[0].Principal != 4500 {
		t.Fatal("mortgage principal counted as invested", cf)
	}
	if code, _ := c.do("GET", "/market/quote/DROP;TABLE", nil); code != 400 {
		t.Error("ticker validation")
	}
	// Trips: tag rows into a trip.
	tx := Tx(t, s.DB, ledger.Tx{Date: "2026-09-20", Amount: E(300), Category: "travel.lodging", AccountID: "swed"})
	var tagged map[string]string
	c.ok("POST", "/trips/tag", map[string]any{"name": "Rome Autumn", "ids": []int64{tx.ID}}, &tagged)
	if tagged["tag"] != "trip:rome-autumn" {
		t.Fatal(tagged)
	}
}

func TestSecretsNeverEchoed(t *testing.T) {
	s, c := newServer(t)
	s.DB.Exec(`INSERT INTO settings(key,value) VALUES('bank','{"application_id":"app","private_key_pem":"-----BEGIN PRIVATE KEY-----SECRET"}')`)
	s.DB.Exec(`INSERT INTO settings(key,value) VALUES('ai','{"api_key":"sk-ant-supersecretkey123","model":"m","enabled":true}')`)
	_, out := c.do("GET", "/bank/settings", nil)
	if strings.Contains(string(out), "SECRET") || !strings.Contains(string(out), `"has_key":true`) {
		t.Error(string(out))
	}
	_, out = c.do("GET", "/ai/settings", nil)
	if strings.Contains(string(out), "supersecretkey") || !strings.Contains(string(out), `"has_key":true`) {
		t.Error(string(out))
	}
	// Saving without a key keeps the stored one.
	c.ok("PUT", "/ai/settings", map[string]any{"model": "claude-sonnet-5-5"}, nil)
	var raw string
	s.DB.QueryRow(`SELECT value FROM settings WHERE key='ai'`).Scan(&raw)
	if !strings.Contains(raw, "supersecretkey") || !strings.Contains(raw, "claude-sonnet-5-5") {
		t.Error(raw)
	}
	_, out = c.do("GET", "/export/backup.json", nil)
	if strings.Contains(string(out), "supersecretkey") || strings.Contains(string(out), "SECRET") {
		t.Error("plain backup leaked a secret")
	}
	_, out = c.do("GET", "/export/backup.json?secrets=1", nil)
	if !strings.Contains(string(out), "supersecretkey") {
		t.Error("a with-secrets backup must carry them")
	}
}

func TestBackupRestoreThroughAPI(t *testing.T) {
	s, c := newServer(t)
	Tx(t, s.DB, ledger.Tx{Date: "2026-09-01", Amount: E(12.34), Category: "food", Merchant: "Lidl", AccountID: "swed", Tags: []string{"kids"}})
	Bal(t, s.DB, "swed", "2026-09-30", 999.99)
	_, first := c.do("GET", "/export/backup.json", nil)

	_, c2 := newServer(t)
	if code, _ := c2.do("POST", "/import/backup", first); code != 400 {
		t.Fatal("restore without confirm must be refused")
	}
	var res map[string]map[string]int
	c2.ok("POST", "/import/backup?confirm=replace", first, &res)
	if res["restored"]["transactions"] != 1 {
		t.Fatal(res)
	}
	_, second := c2.do("GET", "/export/backup.json", nil)
	strip := func(b []byte) string {
		var m map[string]any
		json.Unmarshal(b, &m)
		delete(m, "exported_at")
		o, _ := json.Marshal(m)
		return string(o)
	}
	if strip(first) != strip(second) {
		t.Fatal("backup → restore → backup changed the data")
	}
}

func TestImportV1AndExports(t *testing.T) {
	_, c := newServer(t)
	v1 := []byte(`{"transactions":[{"id":7,"date":"2026-01-02","type":"expense","amount_eur":5,"category":"Food","comment":"MAXIMA","labels":"groceries"}],
	  "balances":[{"id":1,"date":"2026-01-31","total_eur":10,"swed":10}],"accounts":[],"budgets":[],"label_rules":[],"assets":[],"stock_trades":[]}`)
	if code, _ := c.do("POST", "/import/v1", v1); code != 400 {
		t.Fatal("confirm required")
	}
	var rep map[string]any
	c.ok("POST", "/import/v1?confirm=replace", v1, &rep)
	if rep["transactions"].(float64) != 1 {
		t.Fatal(rep)
	}
	code, csv := c.do("GET", "/export/transactions.csv", nil)
	if code != 200 || !strings.Contains(string(csv), "food.groceries") || !strings.Contains(string(csv), "Maxima") {
		t.Fatal(string(csv))
	}
	c.ok("POST", "/goals", map[string]any{"name": "Rome", "target": 150000, "tag": "trip:rome"}, nil)
	code, z := c.do("GET", "/export/ai.zip", nil)
	if code != 200 {
		t.Fatal(code)
	}
	zr, err := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	body := map[string]string{}
	for _, f := range zr.File {
		names[f.Name] = true
		if rc, err := f.Open(); err == nil {
			b, _ := io.ReadAll(rc)
			body[f.Name] = string(b)
			rc.Close()
		}
	}
	if len(zr.File) > 10 {
		t.Errorf("%d files — chat assistants take at most 10 per prompt", len(zr.File))
	}
	for _, want := range []string{"PROMPT.md", "transactions.csv", "cashflow_monthly.csv", "networth_monthly.csv", "balances.csv", "loans.csv", "reference.json", "today.json", "goals_and_trips.json"} {
		if !names[want] {
			t.Errorf("ai.zip missing %s", want)
		}
	}
	if g := body["goals_and_trips.json"]; !strings.Contains(g, `"Rome"`) || !strings.Contains(g, `"planned_trips": [`) {
		t.Errorf("goals and planned trips missing from the AI export:\n%s", g)
	}
	if !strings.Contains(body["today.json"], `"budget_this_month"`) || !strings.Contains(body["PROMPT.md"], "goals_and_trips.json") {
		t.Errorf("today.json or PROMPT.md incomplete")
	}
	req, _ := http.NewRequest("GET", c.base+"/export/ai.zip", nil)
	if res, err := c.http.Do(req); err != nil || !strings.Contains(res.Header.Get("Content-Disposition"), "finance-for-ai-") {
		t.Errorf("export name: %v %v", err, res.Header)
	}
	c.ok("POST", "/backups", nil, nil)
	var b struct {
		Snapshots []map[string]any `json:"snapshots"`
	}
	c.ok("GET", "/backups", nil, &b)
	if len(b.Snapshots) == 0 {
		t.Fatal("manual snapshot")
	}
}

func TestCategoriesAccountsRulesTags(t *testing.T) {
	s, c := newServer(t)
	var cat ledger.Category
	c.ok("POST", "/categories", map[string]any{"parent": "food", "name": "Bakery"}, &cat)
	if cat.ID != "food.bakery" {
		t.Fatal(cat)
	}
	var acct ledger.Account
	c.ok("POST", "/accounts", map[string]any{"name": "Luminor Savings", "kind": "savings", "liquid": true}, &acct)
	if acct.ID != "luminor_savings" {
		t.Fatal(acct)
	}
	if code, _ := c.do("POST", "/accounts", map[string]any{"name": "Luminor Savings", "kind": "savings"}); code != 400 {
		t.Fatal("duplicate account")
	}
	Tx(t, s.DB, ledger.Tx{Date: "2026-09-01", Amount: E(9), Category: "leisure", Merchant: "Patreon", AccountID: "swed"})
	var prev struct {
		Matches int `json:"matches"`
	}
	c.ok("POST", "/rules/preview", map[string]any{"pattern": "patreon"}, &prev)
	if prev.Matches != 1 {
		t.Fatal(prev)
	}
	var r ledger.Rule
	c.ok("POST", "/rules", map[string]any{"pattern": "patreon", "set_category": "subscriptions.creators", "enabled": true}, &r)
	var applied map[string]int
	c.ok("POST", "/rules/"+itoa(r.ID)+"/apply", nil, &applied)
	if applied["changed"] != 1 {
		t.Fatal(applied)
	}
	if code, _ := c.do("POST", "/rules", map[string]any{}); code != 400 {
		t.Fatal("empty rule accepted")
	}
}

func itoa(i int64) string {
	b, _ := json.Marshal(i)
	return string(b)
}

func TestNewInsightAndTidyEndpoints(t *testing.T) {
	s, c := newServer(t)
	Tx(t, s.DB, ledger.Tx{Date: "2026-09-02", Amount: E(30), Category: "food.restaurants", Merchant: "Jammi", AccountID: "swed"})
	Tx(t, s.DB, ledger.Tx{Date: today6(), Amount: E(12), Category: "food", Merchant: "Jammi", AccountID: "swed", Tags: []string{"kristina"}})
	for _, p := range []string{"/insights/month", "/insights/month?month=2026-09", "/checks", "/networth/movement", "/tags/suggestions", "/ai/topups", "/insights/pace", "/balances/table?page=1&size=50", "/portfolio/history?range=1y", "/tags/stats", "/rules/stats", "/categories/usage", "/accounts/usage"} {
		if code, out := c.do("GET", p, nil); code != 200 {
			t.Errorf("GET %s → %d %s", p, code, out)
		}
	}
	var tidy []struct {
		ID        int64  `json:"id"`
		Suggested string `json:"suggested"`
	}
	c.ok("GET", "/tidy", nil, &tidy)
	if len(tidy) != 1 || tidy[0].Suggested != "food.restaurants" {
		t.Fatalf("history suggests the leaf for a vague row: %+v", tidy)
	}
	var bd struct {
		Tags []map[string]any `json:"tags"`
	}
	c.ok("GET", "/insights/breakdown?preset=12m", nil, &bd)
	if len(bd.Tags) != 1 {
		t.Fatal(bd)
	}
	// Top-ups: add, list, delete.
	c.ok("POST", "/ai/topups", map[string]any{"amount_usd": 10, "note": "card"}, nil)
	var tops []map[string]any
	c.ok("GET", "/ai/topups", nil, &tops)
	c.ok("DELETE", "/ai/topups/"+itoa(int64(tops[0]["id"].(float64))), nil, nil)
	c.ok("GET", "/ai/topups", nil, &tops)
	if len(tops) != 0 {
		t.Fatal("top-up delete")
	}
	// AI routes fail cleanly without a key; an empty portfolio still has scenarios.
	for _, r := range []struct {
		path string
		body any
	}{{"/ai/assist", map[string]any{"text": "coffee 4.50"}}, {"/ai/tidy", map[string]any{"ids": []int64{tidy[0].ID}}}} {
		if code, _ := c.do("POST", r.path, r.body); code < 400 || code >= 500 {
			t.Errorf("POST %s without AI → %d", r.path, code)
		}
	}
	if code, out := c.do("GET", "/portfolio/scenarios", nil); code != 200 {
		t.Errorf("scenarios → %d %s", code, out)
	}
	// purpose=export does not count as the owner's backup.
	c.do("GET", "/export/backup.json?purpose=export", nil)
	var b map[string]any
	c.ok("GET", "/backups", nil, &b)
	if b["last_download"] != "" {
		t.Fatal("purpose=export bumped the backup marker")
	}
	c.do("GET", "/export/backup.json", nil)
	c.ok("GET", "/backups", nil, &b)
	if b["last_download"] == "" {
		t.Fatal("a real download records the marker")
	}
}

func TestRecurringCRUD(t *testing.T) {
	_, c := newServer(t)
	var it map[string]any
	c.ok("POST", "/recurring", map[string]any{"merchant": "Landlord", "category": "housing.rent", "cadence": "monthly", "amount": 600, "next_date": "2099-01-10"}, &it)
	id := itoa(int64(it["id"].(float64)))
	var rec struct {
		Items  []map[string]any `json:"items"`
		Hidden []map[string]any `json:"hidden"`
		Total  float64          `json:"monthly_total"`
	}
	c.ok("GET", "/insights/recurring", nil, &rec)
	if len(rec.Items) != 1 || rec.Items[0]["source"] != "manual" || rec.Total != 600 {
		t.Fatalf("%+v", rec)
	}
	c.ok("PUT", "/recurring/"+id, map[string]any{"merchant": "Landlord", "cadence": "yearly", "amount": 1200, "hidden": true}, nil)
	c.ok("GET", "/insights/recurring", nil, &rec)
	if len(rec.Items) != 0 || len(rec.Hidden) != 1 {
		t.Fatalf("hide: %+v", rec)
	}
	if code, _ := c.do("POST", "/recurring", map[string]any{"merchant": ""}); code != 400 {
		t.Error("empty merchant", code)
	}
	if code, _ := c.do("PUT", "/recurring/9999", map[string]any{"merchant": "x"}); code != 404 {
		t.Error("missing id", code)
	}
	c.ok("DELETE", "/recurring/"+id, nil, nil)
	c.ok("GET", "/insights/recurring", nil, &rec)
	if len(rec.Items)+len(rec.Hidden) != 0 {
		t.Fatal("delete")
	}
}

func TestPrefsPersist(t *testing.T) {
	_, c := newServer(t)
	var p map[string]any
	c.ok("GET", "/prefs", nil, &p)
	if p["liquid_only"] != false {
		t.Fatal(p)
	}
	c.ok("PUT", "/prefs", map[string]any{"liquid_only": true}, nil)
	c.ok("PUT", "/prefs", map[string]any{}, nil) // partial update keeps it
	c.ok("PUT", "/prefs", map[string]any{"periods": map[string]string{"wealth": "6m"}}, nil)
	c.ok("PUT", "/prefs", map[string]any{"periods": map[string]string{"cashflow": "ytd"}}, nil) // merges per chart
	c.ok("GET", "/prefs", nil, &p)
	if p["liquid_only"] != true {
		t.Fatal("liquid_only not remembered", p)
	}
	c.ok("PUT", "/prefs", map[string]any{"hidden_accounts": []string{"house", "car"}}, nil)
	c.ok("PUT", "/prefs", map[string]any{"hidden_accounts": []string{"car"}}, nil) // replaced, not merged
	c.ok("GET", "/prefs", nil, &p)
	if h := p["hidden_accounts"].([]any); len(h) != 1 || h[0] != "car" {
		t.Fatal("hidden accounts", h)
	}
	if _, set := p["history_hidden"]; set {
		t.Fatal("history columns start unconfigured (client default applies)")
	}
	c.ok("PUT", "/prefs", map[string]any{"history_hidden": []string{}}, nil) // configured: show everything
	c.ok("GET", "/prefs", nil, &p)
	if h, ok := p["history_hidden"].([]any); !ok || len(h) != 0 {
		t.Fatal("an empty choice is remembered as a choice", p["history_hidden"])
	}
	if per := p["periods"].(map[string]any); per["wealth"] != "6m" || per["cashflow"] != "ytd" {
		t.Fatal("periods", per)
	}
	if code, _ := c.do("PUT", "/prefs", map[string]any{"periods": map[string]string{"x": strings.Repeat("y", 40)}}); code != 400 {
		t.Error("oversized period accepted", code)
	}
}

// The merchants page reads one window: ranked by spend net of refunds, with
// the Ledger's spelling-insensitive merchant match.
func TestMerchantInsights(t *testing.T) {
	s, c := newServer(t)
	Tx(t, s.DB, ledger.Tx{Date: "2026-09-02", Amount: E(30), Category: "food.restaurants", Merchant: "Jammi", AccountID: "swed"})
	Tx(t, s.DB, ledger.Tx{Date: "2026-09-20", Amount: E(12), Category: "food.restaurants", Merchant: "JAMMI", AccountID: "swed"})
	Tx(t, s.DB, ledger.Tx{Date: "2026-09-21", Amount: E(50), Category: "food", Merchant: "IKEA", AccountID: "swed"})
	var out struct {
		Total     float64 `json:"total"`
		Merchants []struct {
			Name   string  `json:"name"`
			Total  float64 `json:"total"`
			Count  int     `json:"count"`
			Months []any   `json:"months"`
		} `json:"merchants"`
		Lapsed []any `json:"lapsed"`
	}
	c.ok("GET", "/insights/merchants?from=2026-09-01&to=2026-09-30", nil, &out)
	if out.Total != 92 || len(out.Merchants) != 2 || out.Merchants[0].Name != "IKEA" || out.Merchants[1].Total != 42 || out.Merchants[1].Count != 2 || len(out.Merchants[1].Months) != 12 || out.Lapsed == nil {
		t.Fatalf("%+v", out)
	}
	var list struct {
		Total int `json:"total"`
	}
	c.ok("GET", "/transactions?merchant=Jammi&from=2026-09-01&to=2026-09-30", nil, &list)
	if list.Total != 2 {
		t.Fatalf("the ledger link finds both spellings: %+v", list)
	}
	for _, p := range []string{"/insights/merchants?from=nope&to=2026-09-30", "/insights/merchants?from=2026-09-01&to=2026-13-40"} {
		if code, _ := c.do("GET", p, nil); code != 400 {
			t.Errorf("GET %s → %d", p, code)
		}
	}
}

func today6() string { return time.Now().AddDate(0, 0, -3).Format("2006-01-02") }

func TestDemoModeIsolated(t *testing.T) {
	s, c := newServer(t)
	Tx(t, s.DB, ledger.Tx{Date: "2026-09-01", Amount: E(12), Category: "food", AccountID: "swed", Merchant: "RealShop"})
	var st map[string]bool
	c.ok("GET", "/demo", nil, &st)
	if st["on"] {
		t.Fatal("demo starts off")
	}
	c.ok("PUT", "/demo", map[string]bool{"on": true}, nil)
	var accts []map[string]any
	c.ok("GET", "/accounts", nil, &accts)
	ids := map[string]bool{}
	for _, a := range accts {
		ids[a["id"].(string)] = true
	}
	if !ids["broker"] || ids["ibkr"] {
		t.Fatalf("demo accounts expected: %v", ids)
	}
	var list struct {
		Total int `json:"total"`
	}
	c.ok("GET", "/transactions?limit=1&from=2000-01-01", nil, &list)
	if list.Total < 600 {
		t.Fatalf("demo transactions: %d", list.Total)
	}
	// Edits in demo mode land in the demo database only.
	c.ok("POST", "/transactions", map[string]any{"date": "2026-09-02", "amount": 5, "category": "food", "account_id": "swed", "merchant": "DemoOnly"}, nil)
	var n int
	s.DB.QueryRow(`SELECT COUNT(*) FROM transactions WHERE merchant='DemoOnly'`).Scan(&n)
	if n != 0 {
		t.Fatal("a demo edit reached the real database")
	}
	// Real files, credentials and money flows are out of reach.
	for _, p := range [][2]string{{"GET", "/backups"}, {"POST", "/backups"}, {"GET", "/export/backup.json"}, {"PUT", "/bank/settings"}, {"POST", "/bank/sync"},
		{"PUT", "/ai/settings"}, {"POST", "/import/backup?confirm=replace"}, {"POST", "/ibkr/sync"}, {"GET", "/ibkr"}} {
		if code, _ := c.do(p[0], p[1], map[string]any{}); code != 409 {
			t.Errorf("%s %s in demo: %d, want 409", p[0], p[1], code)
		}
	}
	// The real lock still guards demo data, and API tokens can't flip the switch.
	a := &auth.Service{DB: s.DB}
	a.SetupPin("", "1234")
	if code, _ := c.with("X-Fresh", "1").do("GET", "/overview", nil); code != 401 {
		t.Errorf("demo data without a session: %d", code)
	}
	rw, _ := a.MintToken(true)
	if code, _ := c.with("Authorization", "Bearer "+rw).do("PUT", "/demo", map[string]bool{"on": false}); code != 403 {
		t.Errorf("token toggled demo: %d", code)
	}
	c.ok("POST", "/auth/pin/login", map[string]string{"pin": "1234"}, nil)
	// Reset regenerates; switching off brings the real data back.
	c.ok("POST", "/demo/reset", nil, nil)
	c.ok("GET", "/transactions?q=DemoOnly&from=2000-01-01", nil, &list)
	if list.Total != 0 {
		t.Error("reset keeps edits")
	}
	// Handing over an unlocked device in demo mode: no way back to the real
	// data, and no way to plant a passkey, token or new PIN for later.
	c.ok("GET", "/demo", nil, &st)
	if !st["protected"] {
		t.Error("demo with a PIN should report protected")
	}
	for _, body := range []map[string]any{{"on": false}, {"on": false, "pin": "0000"}} {
		if code, _ := c.do("PUT", "/demo", body); code != 403 {
			t.Errorf("left demo with %v: %d", body, code)
		}
	}
	for _, p := range [][2]string{{"POST", "/auth/passkey/register/begin"}, {"POST", "/auth/token"}, {"DELETE", "/auth/token"}, {"POST", "/auth/pin/setup"}, {"POST", "/auth/pin/disable"}, {"DELETE", "/auth/passkeys/1"}} {
		if code, _ := c.do(p[0], p[1], map[string]any{"current": "1234", "pin": "5678"}); code != 409 {
			t.Errorf("%s %s in demo: %d, want 409", p[0], p[1], code)
		}
	}
	c.ok("PUT", "/demo", map[string]any{"on": false, "pin": "1234"}, nil)
	c.ok("GET", "/transactions?q=RealShop&from=2000-01-01", nil, &list)
	if list.Total != 1 {
		t.Error("real data after leaving demo")
	}
}

// The nginx gates answer from cookies only — nginx owns the paths:
// /auth/gate = a live session; /auth/gate/open = a passkey exists or a session.
func TestAuthGate(t *testing.T) {
	s, c := newServer(t)
	gate := func(path string, withSession bool) int {
		t.Helper()
		req, _ := http.NewRequest("GET", c.base+path, nil)
		// A raw URI header must make no difference any more.
		req.Header.Set("X-Original-URI", "/")
		hc := &http.Client{}
		if withSession {
			hc = c.http // carries the session cookie from logging in
		}
		res, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	check := func(label string, gateWant, openWant int) {
		t.Helper()
		if g, o := gate("/auth/gate", false), gate("/auth/gate/open", false); g != gateWant || o != openWant {
			t.Errorf("%s: gate %d open %d, want %d %d", label, g, o, gateWant, openWant)
		}
	}
	check("no lock", 401, 401)
	a := &auth.Service{DB: s.DB}
	a.SetupPin("", "1234")
	check("PIN, no passkey", 401, 401)
	s.DB.Exec(`INSERT INTO webauthn_credentials(name,credential,created_at) VALUES('phone',x'00','x')`)
	check("passkey, no session", 401, 204)
	c.ok("POST", "/auth/pin/login", map[string]string{"pin": "1234"}, nil)
	if gate("/auth/gate", true) != 204 || gate("/auth/gate/open", true) != 204 {
		t.Error("a live session should pass both gates")
	}
	req, _ := http.NewRequest("GET", c.base+"/auth/gate", nil)
	req.AddCookie(&http.Cookie{Name: "ft_session", Value: "forged"})
	if res, _ := http.DefaultClient.Do(req); res.StatusCode != 401 {
		t.Error("forged session passed")
	}
}

// IBKR tokens are secrets: never in the status the UI reads, never in a
// backup without secrets.
func TestIBKRTokensStayPrivate(t *testing.T) {
	s, c := newServer(t)
	s.DB.Exec(`INSERT INTO settings(key,value) VALUES('ibkr','{"client_id":"cid","access_token":"AT-secret","refresh_token":"RT-secret","scope":"mcp.read"}')`)
	_, body := c.do("GET", "/ibkr", nil)
	if strings.Contains(string(body), "secret") || !strings.Contains(string(body), `"connected":true`) {
		t.Fatalf("status leaks or is wrong: %s", body)
	}
	_, body = c.do("GET", "/export/backup.json", nil)
	if strings.Contains(string(body), "AT-secret") || strings.Contains(string(body), "RT-secret") {
		t.Fatal("IBKR tokens in a backup without secrets")
	}
	_, body = c.do("GET", "/export/backup.json?secrets=1", nil)
	if !strings.Contains(string(body), "RT-secret") {
		t.Fatal("a backup with secrets should keep the IBKR sign-in")
	}
}

// One-tap sync: crypto revalued at today's price (only today's point, a
// figure typed today is kept), and the answer lists what moved.
func TestSyncRevaluesCrypto(t *testing.T) {
	s, c := newServer(t)
	market.SetQuoteForTest(market.Quote{Ticker: "BTC-EUR", Price: 100000, Currency: "EUR"})
	today := time.Now().Format("2006-01-02")
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	q := 0.01
	p := money.FromFloat(90000)
	wealth.SetBalance(s.DB, "btc_m", yesterday, E(900), &q, &p, "manual")
	var out struct {
		Balances []struct {
			Account string  `json:"account"`
			From    float64 `json:"from"`
			To      float64 `json:"to"`
			Source  string  `json:"source"`
		} `json:"balances"`
		Problems []string `json:"problems"`
	}
	c.ok("POST", "/sync", nil, &out)
	if len(out.Balances) != 1 || out.Balances[0].Account != "btc_m" || out.Balances[0].From != 900 || out.Balances[0].To != 1000 || out.Balances[0].Source != "market" {
		t.Fatalf("changes %+v problems %v", out.Balances, out.Problems)
	}
	// Once a day: a later sync with a new price leaves today's value alone.
	market.SetQuoteForTest(market.Quote{Ticker: "BTC-EUR", Price: 120000, Currency: "EUR"})
	c.ok("POST", "/sync", nil, &out)
	if len(out.Balances) != 0 {
		t.Fatalf("repriced twice in a day: %+v", out.Balances)
	}
	var old int64
	s.DB.QueryRow(`SELECT value FROM balances WHERE account_id='btc_m' AND date=?`, yesterday).Scan(&old)
	if old != int64(E(900)) {
		t.Fatalf("yesterday's value changed: %d", old)
	}
	// Typed by hand today: the sync leaves it alone.
	wealth.SetBalance(s.DB, "btc_m", today, E(950), &q, &p, "manual")
	c.ok("POST", "/sync", nil, &out)
	if len(out.Balances) != 0 {
		t.Fatalf("overwrote a manual figure: %+v", out.Balances)
	}
}

func TestAutoSyncOnOpenIsThrottled(t *testing.T) {
	_, c := newServer(t)
	var first, second, manual map[string]any
	c.ok("POST", "/sync", map[string]any{"auto": true}, &first)
	if first["skipped"] == true {
		t.Fatal("the first open should sync")
	}
	c.ok("POST", "/sync", map[string]any{"auto": true}, &second)
	if second["skipped"] != true {
		t.Fatalf("a second open right away must not sync again: %v", second)
	}
	c.ok("POST", "/sync", map[string]any{}, &manual)
	if manual["skipped"] == true {
		t.Fatal("the Sync button always syncs")
	}
}

// A logo is served only as an image: its own type, no sniffing, and a policy
// that runs nothing even if the picture is opened on its own.
func TestLogoServedAsAnImageOnly(t *testing.T) {
	_, c := newServer(t)
	png := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	c.ok("PUT", "/logos/custom", map[string]any{"merchant": "VMI", "data": png}, nil)
	res, err := c.http.Get(c.base + "/logos/custom-vmi")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	h := res.Header
	if res.StatusCode != 200 || h.Get("Content-Type") != "image/png" || h.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(h.Get("Content-Security-Policy"), "default-src 'none'") || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("logo served with %d %v", res.StatusCode, h)
	}
}

// The FI page asks for the month-by-month projection; the assistants read
// the same route without it, so a get_fi_plan call doesn't carry 121 points.
func TestFIPlanMonthlyPointsOnlyWhenAsked(t *testing.T) {
	_, c := newServer(t)
	code, plain := c.do("GET", "/wealth/fi-plan", nil)
	if code != 200 || bytes.Contains(plain, []byte("payouts_monthly")) || !bytes.Contains(plain, []byte(`"payouts"`)) {
		t.Fatalf("plain read %d: has monthly %v", code, bytes.Contains(plain, []byte("payouts_monthly")))
	}
	code, page := c.do("GET", "/wealth/fi-plan?monthly=1", nil)
	if code != 200 || !bytes.Contains(page, []byte(`"payouts_monthly":[{`)) {
		t.Fatalf("page read %d: %.200s", code, page)
	}
}

// Ticking "recurring payment" on a transaction makes a monthly item from it
// (merchant, category, amount, account, day) and marks it; a second payment
// of the same merchant joins that item rather than making another; unticking
// clears the mark and keeps the item; an unknown item is refused.
func TestMarkingATransactionRecurring(t *testing.T) {
	_, c := newServer(t)
	var octR, novR struct {
		Transaction ledger.Tx `json:"transaction"`
	}
	c.ok("POST", "/transactions", map[string]any{"date": "2026-10-16", "amount": 25, "kind": "expense", "merchant": "Barbara beauty", "category": "health", "account_id": "swed"}, &octR)
	c.ok("POST", "/transactions", map[string]any{"date": "2026-11-14", "amount": 27, "kind": "expense", "merchant": "Barbara beauty", "category": "health", "account_id": "swed"}, &novR)
	oct, nov := octR.Transaction, novR.Transaction

	var made struct {
		RecurringID int64 `json:"recurring_id"`
		Item        struct {
			ID       int64   `json:"id"`
			Merchant string  `json:"merchant"`
			Cadence  string  `json:"cadence"`
			Amount   float64 `json:"amount"`
			Kind     string  `json:"kind"`
			From     string  `json:"from_account"`
			Day      int     `json:"day"`
		} `json:"item"`
	}
	c.ok("PUT", "/transactions/"+itoa(oct.ID)+"/recurring", map[string]any{"create": true}, &made)
	if made.RecurringID == 0 || made.Item.Merchant != "Barbara beauty" || made.Item.Cadence != "monthly" || made.Item.Amount != 25 || made.Item.Kind != "bill" || made.Item.From != "swed" || made.Item.Day != 16 {
		t.Fatalf("made %+v", made)
	}
	var again struct {
		RecurringID int64 `json:"recurring_id"`
	}
	c.ok("PUT", "/transactions/"+itoa(nov.ID)+"/recurring", map[string]any{"create": true}, &again)
	if again.RecurringID != made.RecurringID {
		t.Errorf("second payment made a new item %d, want %d", again.RecurringID, made.RecurringID)
	}
	var st struct {
		RecurringID int64            `json:"recurring_id"`
		Marked      bool             `json:"marked"`
		Items       []map[string]any `json:"items"`
	}
	c.ok("GET", "/transactions/"+itoa(nov.ID)+"/recurring", nil, &st)
	if st.RecurringID != made.RecurringID || !st.Marked || len(st.Items) != 1 {
		t.Errorf("state %+v", st)
	}
	// Saving the transaction from the editor keeps the mark.
	c.ok("PUT", "/transactions/"+itoa(nov.ID), map[string]any{"date": "2026-11-14", "amount": 27, "kind": "expense", "merchant": "Barbara beauty", "category": "health", "account_id": "swed", "note": "cut"}, nil)
	c.ok("GET", "/transactions/"+itoa(nov.ID)+"/recurring", nil, &st)
	if st.RecurringID != made.RecurringID {
		t.Errorf("edit dropped the mark: %+v", st)
	}
	c.ok("PUT", "/transactions/"+itoa(nov.ID)+"/recurring", map[string]any{"recurring_id": 0}, nil)
	c.ok("GET", "/transactions/"+itoa(nov.ID)+"/recurring", nil, &st)
	if st.RecurringID != 0 || len(st.Items) != 1 {
		t.Errorf("after unmarking %+v", st)
	}
	if code, _ := c.do("PUT", "/transactions/"+itoa(nov.ID)+"/recurring", map[string]any{"recurring_id": 999}); code != 400 {
		t.Errorf("unknown item: %d", code)
	}
}

// The page posts the owner's crisis and gets every ready-made one beside
// it; a shock out of range comes back as a sentence.
func TestStressTestFromThePage(t *testing.T) {
	_, c := newServer(t)
	var rep struct {
		Scenarios []struct{ ID string } `json:"scenarios"`
		Custom    *struct{ ID string }  `json:"custom"`
	}
	c.ok("POST", "/wealth/stress", map[string]any{"income_pct": -50, "months": 4}, &rep)
	if len(rep.Scenarios) != 14 || rep.Custom == nil || rep.Custom.ID != "custom" {
		t.Fatalf("%+v", rep)
	}
	code, raw := c.do("POST", "/wealth/stress", map[string]any{"rate_pp": 50})
	if code != 400 || !strings.Contains(string(raw), "points") {
		t.Fatalf("%d %s", code, raw)
	}
}

// Last month on Spending shows the same cards as this month: the pace runs
// over the whole finished month, and its income use is that month's.
func TestPaceForAFinishedMonth(t *testing.T) {
	s, c := newServer(t)
	last := time.Now().AddDate(0, -1, 0)
	month := last.Format("2006-01")
	Tx(t, s.DB, ledger.Tx{Date: month + "-02", Amount: E(40), Category: "food.groceries", AccountID: "swed"})
	Tx(t, s.DB, ledger.Tx{Date: month + "-27", Amount: E(60), Category: "food.groceries", AccountID: "swed"})
	var pts []struct {
		Day     int      `json:"day"`
		Current *float64 `json:"current"`
	}
	c.ok("GET", "/insights/pace?month="+month, nil, &pts)
	if len(pts) != 31 || pts[26].Current == nil || *pts[26].Current != 100 {
		t.Fatalf("whole month, day 27 = 100: %+v", pts[26])
	}
	var out struct {
		Month struct {
			Month string  `json:"month"`
			Spent float64 `json:"spent"`
		} `json:"month"`
	}
	c.ok("GET", "/insights/pace-out?month="+month, nil, &out)
	if out.Month.Month != month || out.Month.Spent != 100 {
		t.Fatalf("income use for %s: %+v", month, out.Month)
	}
	if code, _ := c.do("GET", "/insights/pace?month="+time.Now().AddDate(0, 1, 0).Format("2006-01"), nil); code != 400 {
		t.Errorf("a month ahead: %d", code)
	}
}

// Home's "New since you last looked": rows added after the time Home was
// marked seen (stored in prefs as UTC whole seconds, like created_at).
func TestHomeListsRowsAddedSinceItWasMarkedSeen(t *testing.T) {
	s, c := newServer(t)
	c.ok("POST", "/transactions", map[string]any{"date": "2026-11-20", "kind": "expense", "amount": 5, "category": "food.groceries", "account_id": "swed", "merchant": "Old"}, nil)
	if _, err := s.DB.Exec(`UPDATE transactions SET created_at='2026-11-20T08:00:00Z' WHERE merchant='Old'`); err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	c.ok("PUT", "/prefs", map[string]any{"home_seen": "2026-11-20T10:00:00.250+02:00"}, &p)
	if p["home_seen"] != "2026-11-20T08:00:00Z" {
		t.Fatalf("home_seen stored as %v", p["home_seen"])
	}
	c.ok("POST", "/transactions", map[string]any{"date": "2026-11-21", "kind": "expense", "amount": 7, "category": "food.groceries", "account_id": "swed", "merchant": "New"}, nil)
	var page struct{ Items []ledger.Tx }
	c.ok("GET", "/transactions?created_after=2026-11-20T08:00:00Z", nil, &page)
	if len(page.Items) != 1 || page.Items[0].Merchant != "New" {
		t.Fatalf("new rows %+v", page.Items)
	}
	if code, _ := c.do("PUT", "/prefs", map[string]any{"home_seen": "yesterday"}); code != 400 {
		t.Fatalf("bad time accepted: %d", code)
	}
	// An offset is read as the instant it names, not as text.
	c.ok("GET", "/transactions?created_after=2026-11-20T10:00:00%2B02:00", nil, &page)
	if len(page.Items) != 1 || page.Items[0].Merchant != "New" {
		t.Fatalf("offset time: %+v", page.Items)
	}
	if code, _ := c.do("GET", "/transactions?created_after=soon", nil); code != 400 {
		t.Fatalf("bad created_after: %d", code)
	}
	// "now" is stamped with the server's clock, the one created_at uses.
	c.ok("PUT", "/prefs", map[string]any{"home_seen": "now"}, &p)
	if at, err := time.Parse(time.RFC3339, fmt.Sprint(p["home_seen"])); err != nil || time.Since(at) > time.Minute {
		t.Fatalf("home_seen now = %v", p["home_seen"])
	}
}

// fakeDaily is five years of a flat €100 market, for any symbol.
func fakeDaily(string) (*market.Series, error) {
	bars := make([]market.Bar, 1300)
	for i := range bars {
		bars[i] = market.Bar{Date: fmt.Sprintf("2021-%04d", i), High: 100.1, Low: 99.9, Close: 100}
	}
	return &market.Series{Currency: "EUR", Bars: bars}, nil
}

// The page gets each fund with its ladder and chart; the AI tools ask for
// the brief form, which leaves the chart out.
func TestDipPlanReadsEachFund(t *testing.T) {
	s, c := newServer(t)
	s.Daily = fakeDaily
	type plan struct {
		Funds []struct {
			Symbol string            `json:"symbol"`
			Levels []json.RawMessage `json:"levels"`
			Chart  []json.RawMessage `json:"chart"`
		} `json:"funds"`
	}
	var full, brief plan
	c.ok("GET", "/market/dips", nil, &full)
	c.ok("GET", "/market/dips?brief=1", nil, &brief)
	if len(full.Funds) != 5 || full.Funds[0].Symbol != "VWCE.DE" || len(full.Funds[0].Levels) != 4 || len(full.Funds[0].Chart) == 0 {
		t.Fatalf("%+v", full)
	}
	if len(brief.Funds) != 5 || brief.Funds[0].Chart == nil || len(brief.Funds[0].Chart) != 0 {
		t.Fatalf("%+v", brief)
	}
}

// The dip plan's funds are saved from the page; a bad ticker or a negative
// reserve comes back as a sentence and nothing is saved.
func TestDipPlanSettingsFromThePage(t *testing.T) {
	_, c := newServer(t)
	var got struct {
		Funds []struct {
			Symbol  string  `json:"symbol"`
			Reserve float64 `json:"reserve"`
		} `json:"funds"`
	}
	c.ok("PUT", "/market/dips/settings", map[string]any{"funds": []map[string]any{{"symbol": "vwce.de", "reserve": 3000}}}, &got)
	if len(got.Funds) != 1 || got.Funds[0].Symbol != "VWCE.DE" || got.Funds[0].Reserve != 3000 {
		t.Fatalf("%+v", got)
	}
	code, raw := c.do("PUT", "/market/dips/settings", map[string]any{"funds": []map[string]any{{"symbol": "VWCE.DE", "reserve": -5}}})
	if code != 400 || !strings.Contains(string(raw), "negative") {
		t.Fatalf("%d %s", code, raw)
	}
}

// The bets plan starts from the single stocks held at Revolut Stocks —
// funds and anything on the ETF plan left out — and keeps its own marks.
func TestDipBetsStartFromRevolutStocks(t *testing.T) {
	s, c := newServer(t)
	s.Daily = fakeDaily
	if _, err := ledger.SaveAccount(s.DB, ledger.Account{ID: "revolut_stocks", Name: "Revolut Stocks", Kind: "brokerage", Liquid: true}); err != nil {
		t.Fatal(err)
	}
	for _, tr := range []map[string]any{
		{"date": "2026-03-01", "account_id": "revolut_stocks", "action": "buy", "ticker": "OKLO", "shares": 10, "price": 20, "currency": "EUR"}, // the fake prices are in EUR
		{"date": "2026-03-01", "account_id": "revolut_stocks", "action": "buy", "ticker": "VWCE", "shares": 1, "price": 150, "currency": "EUR"},
		{"date": "2026-03-01", "account_id": "revolut_stocks", "action": "buy", "ticker": "VALL", "shares": 1, "price": 4, "currency": "EUR"},
		{"date": "2026-03-01", "account_id": "revolut_stocks", "action": "buy", "ticker": "MU", "shares": 1, "price": 90, "currency": "USD"},
		{"date": "2026-04-01", "account_id": "revolut_stocks", "action": "sell", "ticker": "MU", "shares": 1, "price": 95, "currency": "USD"},
	} {
		c.ok("POST", "/trades", tr, nil)
	}
	var p struct {
		Funds []struct{ Symbol string } `json:"funds"`
	}
	c.ok("GET", "/market/dips?plan=bets", nil, &p)
	if len(p.Funds) != 1 || p.Funds[0].Symbol != "OKLO" {
		t.Fatalf("%+v", p)
	}
	// unsaved, the defaults still carry the trades: OKLO's buy is on its chart
	var withBuys struct {
		Funds []struct {
			Buys []struct{ Price float64 } `json:"buys"`
		} `json:"funds"`
	}
	c.ok("GET", "/market/dips?plan=bets", nil, &withBuys)
	if len(withBuys.Funds[0].Buys) != 1 || withBuys.Funds[0].Buys[0].Price != 20 {
		t.Fatalf("buys %+v", withBuys)
	}
	if code, _ := c.do("GET", "/market/dips?plan=stamps", nil); code != 400 {
		t.Fatal("unknown plan accepted")
	}
}

// A symbol lives on one plan only: the bets can't take a fund's ticker.
func TestDipBetsRejectAFundsSymbol(t *testing.T) {
	_, c := newServer(t)
	code, raw := c.do("PUT", "/market/dips/settings?plan=bets", map[string]any{"funds": []map[string]any{{"symbol": "VWCE.DE", "reserve": 100}}})
	if code != 400 || !strings.Contains(string(raw), "already on the funds plan") {
		t.Fatalf("%d %s", code, raw)
	}
	var got struct {
		Funds []struct{ Symbol string } `json:"funds"`
	}
	c.ok("PUT", "/market/dips/settings?plan=bets", map[string]any{"funds": []map[string]any{{"symbol": "OKLO", "reserve": 100}}}, &got)
	var funds struct {
		Settings struct {
			Funds []struct{ Symbol string } `json:"funds"`
		} `json:"settings"`
	}
	c.ok("GET", "/market/dips?brief=1", nil, &funds) // the funds plan is untouched
	if len(got.Funds) != 1 || len(funds.Settings.Funds) != 5 {
		t.Fatalf("%+v %+v", got, funds)
	}
}

// The bitcoin plan starts with BTC-EUR and lives apart from the others.
func TestDipCryptoPlan(t *testing.T) {
	s, c := newServer(t)
	s.Daily = fakeDaily
	var p struct {
		Funds []struct{ Symbol string } `json:"funds"`
	}
	c.ok("GET", "/market/dips?plan=crypto", nil, &p)
	if len(p.Funds) != 1 || p.Funds[0].Symbol != "BTC-EUR" {
		t.Fatalf("%+v", p)
	}
	if code, raw := c.do("PUT", "/market/dips/settings?plan=bets", map[string]any{"funds": []map[string]any{{"symbol": "BTC-EUR"}}}); code != 400 || !strings.Contains(string(raw), "crypto plan") {
		t.Fatalf("%d %s", code, raw)
	}
}

// One ticker, one plan: OKLO.DE can't join a plan while OKLO is a bet.
func TestDipOneTickerOnePlan(t *testing.T) {
	_, c := newServer(t)
	c.ok("PUT", "/market/dips/settings?plan=bets", map[string]any{"funds": []map[string]any{{"symbol": "OKLO"}}}, nil)
	if code, raw := c.do("PUT", "/market/dips/settings?plan=crypto", map[string]any{"funds": []map[string]any{{"symbol": "OKLO.DE"}}}); code != 400 || !strings.Contains(string(raw), "OKLO is already on the bets plan") {
		t.Fatalf("%d %s", code, raw)
	}
}

// A seasonal profile set through PATCH survives a full PUT that doesn't
// mention it (the Budget editor's save), goes with season: null, and a
// month's override set through PATCH is that month only.
func TestSeasonalProfileThroughTheAPI(t *testing.T) {
	_, c := newServer(t)
	var b struct {
		ID     int64        `json:"id"`
		Season *[12]float64 `json:"season"`
	}
	w := []float64{2, 2, 2, 1, 1, 0.5, 0.5, 0.5, 0.5, 0.5, 1, 1.5}
	c.ok("PATCH", "/budgets", map[string]any{"name": "Utilities", "kind": "spending", "categories": []string{"utilities"}, "amount": 200, "season": w}, &b)
	if b.Season == nil || b.Season[0] < 1.8 { // scaled to average 1.00 (these add to 13)
		t.Fatalf("season %+v", b.Season)
	}
	c.ok("PUT", fmt.Sprintf("/budgets/%d", b.ID), map[string]any{"name": "Utilities", "kind": "spending", "categories": []string{"utilities"}, "amount": 200}, nil)
	var got struct {
		Season *[12]float64 `json:"season"`
		Steps  []struct {
			FromMonth string `json:"from_month"`
			Override  bool   `json:"override"`
		} `json:"steps"`
	}
	var all []json.RawMessage
	c.ok("GET", "/budgets", nil, &all)
	json.Unmarshal(all[0], &got)
	if got.Season == nil {
		t.Fatal("a PUT without season dropped the profile")
	}
	c.ok("PATCH", "/budgets", map[string]any{"id": b.ID, "amount": 500, "from_month": "2027-03", "override": true}, nil)
	c.ok("PATCH", "/budgets", map[string]any{"id": b.ID, "season": nil}, nil)
	c.ok("GET", "/budgets", nil, &all)
	got.Season = nil
	json.Unmarshal(all[0], &got)
	if got.Season != nil || len(got.Steps) != 2 || !got.Steps[1].Override {
		t.Errorf("after null: %+v", got)
	}
	var sugg struct {
		Weights [12]float64 `json:"weights"`
	}
	c.ok("GET", fmt.Sprintf("/budgets/%d/season-suggestion", b.ID), nil, &sugg)
	if sugg.Weights[0] != 1 {
		t.Errorf("no history should suggest even: %v", sugg.Weights)
	}
	if code, _ := c.do("PATCH", "/budgets", map[string]any{"id": b.ID, "season": []float64{1, 2}}); code != 400 {
		t.Errorf("a short profile: %d", code)
	}
}
