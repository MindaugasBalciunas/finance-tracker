package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"ft/internal/cfo"
	"ft/internal/insights"
	"ft/internal/ledger"
	"ft/internal/money"
	"ft/internal/plan"
	"ft/internal/wealth"
)

// ── insights ────────────────────────────────────────────────────────

func window(r *http.Request) (string, string) {
	q := r.URL.Query()
	if q.Get("from") != "" && q.Get("to") != "" {
		return q.Get("from"), q.Get("to")
	}
	return insights.Window(q.Get("preset"), time.Now())
}

func (s *Server) insightRoutes() {
	s.handle("GET /api/overview", func(w http.ResponseWriter, r *http.Request) (any, error) {
		s.rememberOrigin(r)
		return cfo.BuildOverview(s.DB, time.Now(), s.Bank.OpenCount())
	})
	// The income declaration ahead: estimates from the ledger.
	s.handle("GET /api/tax", func(w http.ResponseWriter, r *http.Request) (any, error) {
		y := qint(r, "year", time.Now().Year())
		if y < 2000 || y > 2100 {
			return nil, bad("invalid year")
		}
		return cfo.Tax(s.DB, y, time.Now())
	})
	s.handle("PUT /api/tax/settings", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in cfo.TaxSettings
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		if err := cfo.SaveTaxSettings(s.DB, in); err != nil {
			return nil, err
		}
		return in, nil
	})
	// The month close: data steps tick themselves, decisions are ticked here.
	s.handle("GET /api/close", func(w http.ResponseWriter, r *http.Request) (any, error) {
		m := r.URL.Query().Get("month")
		if m == "" {
			m = ledger.AddMonths(time.Now(), -1)
		}
		return cfo.Close(s.DB, m, time.Now())
	})
	s.handle("PUT /api/close", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in struct {
			Month string `json:"month"`
			Step  string `json:"step"`
			Done  bool   `json:"done"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		if err := cfo.TickClose(s.DB, in.Month, in.Step, in.Done); err != nil {
			return nil, bad(err.Error())
		}
		return cfo.Close(s.DB, in.Month, time.Now())
	})
	s.handle("POST /api/close/finish", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in struct {
			Month string `json:"month"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		if err := cfo.FinishClose(s.DB, in.Month); err != nil {
			return nil, bad(err.Error())
		}
		return cfo.Close(s.DB, in.Month, time.Now())
	})
	// Fun facts from the whole history: employers, favourite shops, habits, records.
	s.handle("GET /api/insights/fun", func(w http.ResponseWriter, r *http.Request) (any, error) {
		txs, err := ledger.All(s.DB, ledger.Filter{})
		if err != nil {
			return nil, err
		}
		cats, _ := ledger.CategoryMap(s.DB)
		q := r.URL.Query()
		return insights.FunFacts(txs, cats, time.Now(), q.Get("from"), q.Get("to"), plan.LoadSettings(s.DB).Salary()), nil
	})
	s.handle("GET /api/insights/summary", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return cfo.BuildSummary(s.DB, time.Now())
	})
	s.handle("GET /api/insights/cashflow", func(w http.ResponseWriter, r *http.Request) (any, error) {
		q := r.URL.Query()
		from, to := q.Get("from"), q.Get("to")
		salary := plan.LoadSettings(s.DB).Salary()
		loadTo := to
		if t, err := time.Parse("2006-01-02", to); err == nil { // a late salary still reaches its month
			loadTo = t.AddDate(0, 0, plan.MaxSalaryDays(salary)).Format("2006-01-02")
		}
		txs, err := ledger.All(s.DB, ledger.Filter{From: from, To: loadTo})
		if err != nil {
			return nil, err
		}
		cats, _ := ledger.CategoryMap(s.DB)
		g := q.Get("granularity")
		if g != "year" {
			g = "month"
		}
		flows := insights.CashFlowRange(txs, cats, g, from, to, salary)
		if g == "month" {
			if err := cfo.ExpectSalary(s.DB, flows, time.Now()); err != nil {
				return nil, err
			}
		}
		return flows, nil
	})
	s.handle("GET /api/insights/breakdown", func(w http.ResponseWriter, r *http.Request) (any, error) {
		from, to := window(r)
		txs, err := ledger.All(s.DB, ledger.Filter{})
		if err != nil {
			return nil, err
		}
		// Top merchants and the largest expenses are choices; alimony, the
		// mortgage and the people paid them are totalled as commitments.
		people := insights.CommitmentPeople(txs)
		choices := insights.Choices(txs, people)
		return map[string]any{"from": from, "to": to, "categories": insights.Breakdown(txs, from, to),
			"merchants": insights.MerchantTotals(choices, from, to, 25), "largest": insights.TopExpenses(choices, from, to, 15),
			"commitments": insights.Commitments(txs, people, from, to), "tags": insights.TagTotals(txs, from, to)}, nil
	})
	// Who was paid: merchants ranked over a window, with trends and the
	// regulars that stopped. Under /api/insights, so read tokens see it like
	// the breakdown (which already lists top merchants).
	s.handle("GET /api/insights/merchants", func(w http.ResponseWriter, r *http.Request) (any, error) {
		from, to := window(r)
		if _, err := time.Parse("2006-01-02", from); err != nil {
			return nil, bad("invalid from date")
		}
		if _, err := time.Parse("2006-01-02", to); err != nil || to < from {
			return nil, bad("invalid to date")
		}
		n := qint(r, "limit", 100)
		if n < 1 || n > 500 {
			n = 100
		}
		txs, err := ledger.All(s.DB, ledger.Filter{To: to})
		if err != nil {
			return nil, err
		}
		return insights.Merchants(txs, from, to, n), nil
	})
	s.handle("GET /api/insights/trends", func(w http.ResponseWriter, r *http.Request) (any, error) {
		months := qint(r, "months", 24)
		if months < 3 || months > 240 {
			months = 24
		}
		from := ledger.AddMonths(time.Now(), -months+1) + "-01"
		txs, err := ledger.All(s.DB, ledger.Filter{From: from, Kind: "expense"})
		if err != nil {
			return nil, err
		}
		level := r.URL.Query().Get("level")
		parent := r.URL.Query().Get("parent")
		m := map[string]map[string]money.Cents{}
		for _, t := range txs {
			key := ledger.Top(t.Category)
			if parent != "" {
				if key != parent {
					continue
				}
				key = t.Category
			} else if level == "leaf" {
				key = t.Category
			}
			if m[t.Date[:7]] == nil {
				m[t.Date[:7]] = map[string]money.Cents{}
			}
			m[t.Date[:7]][key] += t.Amount
		}
		var rows []map[string]any
		for i := months - 1; i >= 0; i-- {
			mo := ledger.AddMonths(time.Now(), -i)
			row := map[string]any{"month": mo}
			for k, v := range m[mo] {
				row[k] = v
			}
			rows = append(rows, row)
		}
		return rows, nil
	})
	// Optional spending: where it goes and the patterns that look like leaks.
	s.handle("GET /api/insights/optional", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return cfo.OptionalInsights(s.DB, time.Now())
	})
	// The owner's verdict on a place or category: worth it, cut, not sure.
	// Session only (not in the token write list). The name and the usual
	// month it is followed up against come from the server's own figures,
	// never from the request.
	s.handle("PUT /api/insights/optional/verdicts", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in struct{ Kind, Key, Verdict string }
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		now := time.Now()
		rep, err := cfo.OptionalInsights(s.DB, now)
		if err != nil {
			return nil, err
		}
		v := insights.Verdict{Kind: in.Kind, Key: in.Key, Verdict: in.Verdict}
		found := false
		for _, it := range rep.Judge.Items {
			if it.Kind == in.Kind && it.Key == in.Key {
				v.Name, v.Usual, found = it.Name, it.Usual, true
			}
		}
		if !found {
			return nil, bad("that place or category isn't among your optional spending")
		}
		if err := insights.SaveVerdict(s.DB, v, now); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil
	})
	s.handle("DELETE /api/insights/optional/verdicts", func(w http.ResponseWriter, r *http.Request) (any, error) {
		q := r.URL.Query()
		return map[string]bool{"ok": true}, insights.DeleteVerdict(s.DB, q.Get("kind"), q.Get("key"))
	})
	// Habits: how often, how big, when — spending by choice, complete months.
	s.handle("GET /api/insights/habits", func(w http.ResponseWriter, r *http.Request) (any, error) {
		months := min(max(qint(r, "months", 24), 1), 240) // YTD in February is one month
		now := time.Now()
		txs, err := ledger.All(s.DB, ledger.Filter{From: insights.HabitsWindow(now, months), Kind: "expense"})
		if err != nil {
			return nil, err
		}
		people, err := ledger.ObligationPayees(s.DB)
		if err != nil {
			return nil, err
		}
		return insights.Habits(txs, people, now, months), nil
	})
	s.handle("GET /api/insights/month", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return cfo.BuildMonthReview(s.DB, r.URL.Query().Get("month"), time.Now())
	})
	// Recorded balances vs the transactions between them, per cash-like
	// account, since from (default 30 days ago).
	s.handle("GET /api/insights/reconcile", func(w http.ResponseWriter, r *http.Request) (any, error) {
		from := r.URL.Query().Get("from")
		if _, err := time.Parse("2006-01-02", from); err != nil {
			from = time.Now().AddDate(0, 0, -30).Format("2006-01-02")
		}
		book, err := wealth.LoadBook(s.DB)
		if err != nil {
			return nil, err
		}
		txs, err := ledger.All(s.DB, ledger.Filter{From: time.Now().AddDate(-1, 0, 0).Format("2006-01-02")})
		if err != nil {
			return nil, err
		}
		return insights.Reconcile(book, txs, from), nil
	})
	s.handle("GET /api/checks", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return cfo.Checks(s.DB, time.Now()), nil
	})
	// ?month=YYYY-MM shows a finished month the same way (the whole month
	// against the one before it and the six before that), so "Last month"
	// on Spending has the same cards as "This month". Default: this month.
	s.handle("GET /api/insights/pace", func(w http.ResponseWriter, r *http.Request) (any, error) {
		at, err := paceAt(r.URL.Query().Get("month"), time.Now())
		if err != nil {
			return nil, err
		}
		txs, err := ledger.All(s.DB, ledger.Filter{From: ledger.AddMonths(at, -7) + "-01", To: at.Format("2006-01-02")})
		if err != nil {
			return nil, err
		}
		return insights.Pace(txs, at), nil
	})
	// The same pace with investing on top of spending (Spending → "with
	// investing"), plus how the month's income was used, by account.
	s.handle("GET /api/insights/pace-out", func(w http.ResponseWriter, r *http.Request) (any, error) {
		now := time.Now()
		at, err := paceAt(r.URL.Query().Get("month"), now)
		if err != nil {
			return nil, err
		}
		salary := plan.LoadSettings(s.DB).Salary()
		// Salary paid early next month may still count for this one.
		to := at.AddDate(0, 0, plan.MaxSalaryDays(salary)).Format("2006-01-02")
		txs, err := ledger.All(s.DB, ledger.Filter{From: ledger.AddMonths(at, -7) + "-01", To: to})
		if err != nil {
			return nil, err
		}
		cats, _ := ledger.CategoryMap(s.DB)
		month := at.Format("2006-01")
		flows := insights.CashFlowRange(txs, cats, "month", month+"-01", month+"-01", salary)
		if len(flows) == 0 {
			flows = []insights.Flow{{Period: month}}
		}
		if err := cfo.ExpectSalary(s.DB, flows, now); err != nil {
			return nil, err
		}
		accts, err := ledger.ListAccounts(s.DB)
		if err != nil {
			return nil, err
		}
		names := map[string]ledger.Account{}
		for _, a := range accts {
			names[a.ID] = a
		}
		upto := make([]ledger.Tx, 0, len(txs))
		for _, t := range txs {
			if t.Date <= at.Format("2006-01-02") {
				upto = append(upto, t)
			}
		}
		return map[string]any{"points": insights.PaceOut(upto, at), "month": insights.MonthIncomeUse(flows[0], txs, names)}, nil
	})
	s.handle("GET /api/insights/recurring", func(w http.ResponseWriter, r *http.Request) (any, error) {
		txs, err := ledger.All(s.DB, ledger.Filter{From: time.Now().AddDate(-2, 0, 0).Format("2006-01-02")})
		if err != nil {
			return nil, err
		}
		rec, hidden, err := insights.RecurringAll(s.DB, txs, time.Now())
		if err != nil {
			return nil, err
		}
		var total money.Cents // costs only: transfers and income are not spending
		for _, x := range rec {
			if x.Kind == "bill" {
				total += x.Monthly
			}
		}
		if hidden == nil {
			hidden = []insights.Recurring{}
		}
		// Suggestions skip anything already listed, saved or dismissed.
		taken := map[string]bool{}
		for _, x := range append(append([]insights.Recurring{}, rec...), hidden...) {
			taken[strings.ToLower(x.Merchant)] = true
		}
		sugg := insights.SuggestRecurring(txs, time.Now(), taken)
		if sugg == nil {
			sugg = []insights.RecurringSuggestion{}
		}
		return map[string]any{"items": rec, "hidden": hidden, "monthly_total": total, "suggestions": sugg}, nil
	})
	saveRecurring := func(w http.ResponseWriter, r *http.Request) (any, error) {
		var it insights.RecurringItem
		if err := decode(r, &it); err != nil {
			return nil, err
		}
		if r.Method == http.MethodPut {
			id, err := idParam(r, "id")
			if err != nil {
				return nil, err
			}
			it.ID = id
		}
		if err := insights.SaveRecurringItem(s.DB, &it); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
			return nil, bad(err.Error())
		}
		return it, nil
	}
	s.handle("POST /api/recurring", saveRecurring)
	s.handle("PUT /api/recurring/{id}", saveRecurring)
	s.handle("DELETE /api/recurring/{id}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		id, err := idParam(r, "id")
		if err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, insights.DeleteRecurringItem(s.DB, id)
	})
	s.handle("GET /api/insights/fi", func(w http.ResponseWriter, r *http.Request) (any, error) {
		txs, err := ledger.All(s.DB, ledger.Filter{From: time.Now().AddDate(-2, 0, 0).Format("2006-01-02")})
		if err != nil {
			return nil, err
		}
		cats, _ := ledger.CategoryMap(s.DB)
		book, err := wealth.LoadBook(s.DB)
		if err != nil {
			return nil, err
		}
		now := time.Now()
		fi := insights.ComputeFI(txs, cats, book, plan.LoadSettings(s.DB), now)
		fi.Emergency = cfo.NetEmergency(s.DB, fi.Emergency, now) // the same months as Home
		return fi, nil
	})
	s.handle("GET /api/insights/review", func(w http.ResponseWriter, r *http.Request) (any, error) {
		year := r.URL.Query().Get("year")
		if len(year) != 4 {
			year = time.Now().Format("2006")
		}
		return s.yearReview(year)
	})
}

// paceAt is the day the pace charts run to: today for this month (or no
// month given), the last day of a finished month. A month ahead is refused.
func paceAt(month string, now time.Time) (time.Time, error) {
	if month == "" || month == now.Format("2006-01") {
		return now, nil
	}
	t, err := time.Parse("2006-01", month)
	if err != nil || month > now.Format("2006-01") {
		return now, bad("month must be YYYY-MM, this month or earlier")
	}
	return t.AddDate(0, 1, -1), nil
}
