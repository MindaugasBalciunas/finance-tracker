// Package api is the HTTP surface: JSON over net/http, one handler file per
// domain, all under /api.
package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ft/internal/ai"
	"ft/internal/auth"
	"ft/internal/bank"
	"ft/internal/bank/openbanking"
	"ft/internal/ibkr"
	"ft/internal/market"
	"ft/internal/oauth"
)

type Server struct {
	DB      *sql.DB
	DBPath  string
	Auth    *auth.Service
	Bank    *bank.Service
	IBKR    *ibkr.Service
	AI      *ai.Assistant
	Version string
	mux     *http.ServeMux

	// Daily is where the dip plan gets daily prices (market.Daily unless a
	// test swaps in a fake, so route tests never reach Yahoo).
	Daily func(symbol string) (*market.Series, error)
	// History and ToEUR price a broker account carried forward on sync
	// (market.History and live FX unless a test swaps in fakes).
	History func(ticker, rng string) ([]market.HistoryPoint, error)
	ToEUR   func(amount float64, cur string) float64

	OAuth     *oauth.Server // connected AI apps (routes_mcp.go)
	PublicURL string        // the app's public address for them; empty = from the request

	// Demo mode (see demo.go): a second Server over fictional data.
	isDemo bool
	demoOn atomic.Bool
	demoMu sync.Mutex
	demo   *Server

	// One sync at a time; lastSync throttles the automatic one on app open.
	syncMu   sync.Mutex
	lastSync atomic.Int64

	chats  chatJobs     // the question being answered in the background
	origin atomic.Value // last app origin written to settings
}

func New(d *sql.DB, dbPath, version string) *Server { return newServer(d, dbPath, version, false) }

func newServer(d *sql.DB, dbPath, version string, isDemo bool) *Server {
	s := &Server{DB: d, DBPath: dbPath, Version: version, Auth: &auth.Service{DB: d}, Bank: &bank.Service{DB: d}, mux: http.NewServeMux(), isDemo: isDemo}
	s.IBKR = ibkr.New(d)
	s.OAuth = &oauth.Server{DB: d}
	s.PublicURL = PublicURLFromEnv()
	// Ask CFO's tools are the MCP tools over these same routes, held to what
	// a read-write connection may reach: it can't accept bank rows, change
	// settings or delete in bulk any more than Claude's connector can.
	s.AI = &ai.Assistant{DB: d, Client: &ai.Client{DB: d}, Call: s.localCaller(oauth.ReadWrite)}
	s.routes()
	if !isDemo {
		s.demoRoutes()
		s.loadDemoFlag()
	}
	return s
}

// Handler is the full middleware chain: panic recovery → cross-site write
// guard → body limits → lock/token auth → routes.
func (s *Server) Handler() http.Handler {
	return s.recoverer(crossOriginGuard(limitBodies(s.authenticate(http.HandlerFunc(s.dispatch)))))
}

// crossOriginGuard rejects state-changing requests a browser sent on behalf
// of another site (CSRF). It trusts Sec-Fetch-Site and falls back to Origin
// vs Host; requests with neither header (curl, the MCP server) are not
// browser requests and pass. This matters most when the app lock is off.
func crossOriginGuard(next http.Handler) http.Handler {
	cop := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := cop.Check(r); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross-origin request blocked"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

const (
	maxBody       = 2 << 20   // ordinary JSON
	maxUploadBody = 200 << 20 // restores, imports, images
)

func limitBodies(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := int64(maxBody)
		p := r.URL.Path
		if strings.HasPrefix(p, "/api/import/") || p == "/api/ai/chat" || p == "/api/ai/scan" {
			limit = maxUploadBody
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handle(pattern string, h func(w http.ResponseWriter, r *http.Request) (any, error)) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		v, err := h(w, r)
		if err != nil {
			writeErr(w, err)
			return
		}
		if v == nil {
			return // handler wrote the response itself
		}
		writeJSON(w, http.StatusOK, v)
	})
}

// HTTPError carries a status.
type HTTPError struct {
	Status int
	Msg    string
}

func (e *HTTPError) Error() string { return e.Msg }

func bad(msg string) error      { return &HTTPError{http.StatusBadRequest, msg} }
func notFound(msg string) error { return &HTTPError{http.StatusNotFound, msg} }

func writeErr(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	var he *HTTPError
	var api *openbanking.APIError
	switch {
	case errors.As(err, &he):
		status = he.Status
	case errors.Is(err, sql.ErrNoRows):
		status = http.StatusNotFound
	case errors.As(err, &api):
		status = http.StatusBadGateway
		if api.Expired() {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "the bank connection has expired — reconnect it", "expired": true})
			return
		}
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		return bad("invalid request body: " + err.Error())
	}
	return nil
}

func idParam(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, bad("invalid id")
	}
	return id, nil
}

func qint(r *http.Request, k string, def int) int {
	if v, err := strconv.Atoi(r.URL.Query().Get(k)); err == nil {
		return v
	}
	return def
}

func qlist(r *http.Request, k string) []string {
	var out []string
	for _, v := range r.URL.Query()[k] {
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				log.Printf("panic %s %s: %v", r.Method, r.URL.Path, v)
				writeJSON(w, 500, map[string]string{"error": "internal error"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

const sessionCookie = "ft_session"

// Read routes a read-only token may use: data, never settings, secrets,
// exports or the chat.
var tokenReadPrefixes = []string{"/api/health", "/api/overview", "/api/transactions", "/api/categories", "/api/accounts", "/api/tags",
	"/api/merchants", "/api/rules", "/api/networth", "/api/balances", "/api/loans", "/api/portfolio", "/api/trades", "/api/market",
	"/api/plan", "/api/forecast", "/api/tax$", "/api/budgets", "/api/planned-items", "/api/trips", "/api/goals", "/api/insights", "/api/bank/inbox", "/api/bank/connections", "/api/ai/context", "/api/ai/notes", "/api/owed", "/api/checks", "/api/ibkr/live$", "/api/wealth/ownership$",
	"/api/wealth/milestones$", "/api/wealth/fees$", "/api/wealth/fi-plan$", "/api/wealth/stress$",
	// How the owner uses the app (pages, dwell, click labels with numbers
	// stripped), so an AI client can suggest layout changes. Reads only:
	// recording and clearing stay with the browser session.
	"/api/usage/summary$", "/api/usage/events$"}

// Writes a read-write token may make: improve the data and manage the plan,
// never move money into the ledger from the bank, delete in bulk or touch
// app settings (keys, security, banks).
// PUT /api/transactions/{id} is the only sub-path write — the split/bulk
// POST routes under /api/transactions/ stay closed.
var tokenWriteRoutes = []struct{ method, prefix string }{
	{"POST", "/api/transactions$"}, {"PUT", "/api/transactions/"}, {"POST", "/api/rules"}, {"PUT", "/api/rules/"}, {"DELETE", "/api/rules/"},
	{"POST", "/api/tags/rename"}, {"PUT", "/api/bank/inbox/"},
	// The plan: budget lines, its settings, trips, recurring items and the
	// assistant's memory — what managing the budget takes.
	{"PATCH", "/api/budgets$"}, {"DELETE", "/api/budgets/"}, {"PATCH", "/api/plan/settings$"}, {"POST", "/api/trips/tag$"},
	{"PUT", "/api/trips/dates$"}, {"DELETE", "/api/trips/dates$"},
	{"POST", "/api/recurring$"}, {"PUT", "/api/recurring/"}, {"DELETE", "/api/recurring/"}, {"POST", "/api/ai/remember$"},
	{"POST", "/api/goals"}, {"PUT", "/api/goals/"},
	// Planned one-offs: managing the plan, like budget lines. Confirming a
	// match only links existing payments; it moves no money.
	// POST sub-paths are /{id}/match and /{id}/status only (TestAuthBoundaries).
	{"POST", "/api/planned-items$"}, {"POST", "/api/planned-items/"}, {"PUT", "/api/planned-items/"}, {"DELETE", "/api/planned-items/"},
	// Writing down a purchase being considered; deciding, rating and
	// deleting stay with the owner.
	{"POST", "/api/plan/decisions$"},
}

// pathUnder matches a route prefix on segment boundaries; a trailing "$"
// demands an exact path, a trailing "/" any sub-path.
func pathUnder(p, prefix string) bool {
	if exact, ok := strings.CutSuffix(prefix, "$"); ok {
		return p == exact
	}
	if strings.HasSuffix(prefix, "/") {
		return strings.HasPrefix(p, prefix)
	}
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

// tokenAllows: reads under tokenReadPrefixes for any token, the listed
// writes for read-write ones only.
func tokenAllows(scope, method, p string) bool {
	if scope == "" {
		return false
	}
	if method == http.MethodGet {
		for _, pre := range tokenReadPrefixes {
			if pathUnder(p, pre) {
				return true
			}
		}
		return false
	}
	if scope != "rw" {
		return false
	}
	// PUT /api/transactions/ above is for editing a transaction; nothing
	// under one (marking it a recurring payment) is reachable with a token.
	if method == "PUT" && strings.HasPrefix(p, "/api/transactions/") && strings.Count(p, "/") > 3 {
		return false
	}
	for _, wr := range tokenWriteRoutes {
		if method == wr.method && pathUnder(p, wr.prefix) {
			return true
		}
	}
	return false
}

func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if !strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/api/auth/") || p == "/api/health" {
			next.ServeHTTP(w, r)
			return
		}
		if !s.Auth.Enabled() {
			next.ServeHTTP(w, r)
			return
		}
		if c, err := r.Cookie(sessionCookie); err == nil && s.Auth.ValidSession(c.Value) {
			next.ServeHTTP(w, r)
			return
		}
		// Bearer token, or X-API-Token when nginx basic auth already owns the
		// Authorization header.
		bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			bearer = r.Header.Get("X-API-Token")
			ok = bearer != ""
		}
		if ok {
			scope := s.Auth.TokenScope(strings.TrimSpace(bearer))
			if scope == "" && oauth.IsAccessToken(strings.TrimSpace(bearer)) {
				scope = s.OAuth.Scope(strings.TrimSpace(bearer))
			}
			if scope == "" {
				writeJSON(w, 401, map[string]string{"error": "invalid API token"})
				return
			}
			if tokenAllows(scope, r.Method, p) {
				next.ServeHTTP(w, r)
				return
			}
			writeJSON(w, 403, map[string]string{"error": "this route is outside the API token's scope"})
			return
		}
		writeJSON(w, 401, map[string]string{"error": "locked"})
	})
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func setSession(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", MaxAge: int(auth.SessionTTL.Seconds()),
		HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode})
}

// hostOrigin prefers the browser's Origin header: proxies may rewrite Host,
// but the WebAuthn RP ID must match what the user sees.
func hostOrigin(r *http.Request) (string, string) {
	if o := r.Header.Get("Origin"); o != "" {
		if u, err := url.Parse(o); err == nil && u.Host != "" {
			return u.Host, o
		}
	}
	scheme := "http"
	if isHTTPS(r) {
		scheme = "https"
	}
	return r.Host, scheme + "://" + r.Host
}

func psu(r *http.Request) openbanking.PSU {
	ip := r.Header.Get("X-Real-IP")
	if ip == "" {
		ip, _, _ = net.SplitHostPort(r.RemoteAddr)
	}
	return openbanking.PSU{IPAddress: ip, UserAgent: r.UserAgent()}
}

func today() string { return time.Now().Format("2006-01-02") }

// rememberOrigin keeps the address the app is opened at, so background
// notifications (alerts) can link back into it. Written only on change.
func (s *Server) rememberOrigin(r *http.Request) {
	// Only behind the app lock: then only the signed-in owner reaches this,
	// and a forged Origin can't plant a link in their notifications.
	if s.isDemo || !s.Auth.Enabled() || r.Header.Get("Origin") == "" && r.Header.Get("Referer") == "" {
		return
	}
	_, origin := hostOrigin(r)
	if u, err := url.Parse(origin); err != nil || u.Scheme == "" || u.Host == "" {
		return
	}
	if prev, _ := s.origin.Load().(string); prev == origin {
		return
	}
	s.origin.Store(origin)
	s.DB.Exec(`INSERT OR REPLACE INTO settings(key,value) VALUES('app_origin',?)`, origin)
}
