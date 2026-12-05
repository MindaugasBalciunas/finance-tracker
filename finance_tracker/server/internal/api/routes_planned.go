package api

import (
	"net/http"
	"sort"
	"time"

	"ft/internal/ledger"
	"ft/internal/plan"
)

// ── planned one-offs ────────────────────────────────────────────────

// plannedView: every planned one-off with its line's name, and the payments
// that look like the planned ones paid, to confirm.
type plannedView struct {
	Items      []plan.PlannedItem `json:"items"`
	Candidates []plan.Candidate   `json:"candidates"`
}

func (s *Server) plannedRoutes() {
	s.handle("GET /api/planned-items", func(w http.ResponseWriter, r *http.Request) (any, error) {
		budgets, err := plan.List(s.DB, true)
		if err != nil {
			return nil, err
		}
		v := plannedView{Items: []plan.PlannedItem{}, Candidates: []plan.Candidate{}}
		lines := map[int64]plan.Budget{}
		for _, b := range budgets {
			lines[b.ID] = b
			v.Items = append(v.Items, b.PlannedItems...)
		}
		sortPlanned(v.Items)
		// Payments up to 45 days either side of the planned ones still open.
		from := time.Now().AddDate(-1, -2, 0).Format("2006-01-02")
		txs, err := ledger.All(s.DB, ledger.Filter{From: from})
		if err != nil {
			return nil, err
		}
		v.Candidates = plan.Candidates(v.Items, lines, txs)
		return v, nil
	})
	save := func(w http.ResponseWriter, r *http.Request) (any, error) {
		var p plan.PlannedItem
		if err := decode(r, &p); err != nil {
			return nil, err
		}
		p.ID = 0
		if r.PathValue("id") != "" {
			id, err := idParam(r, "id")
			if err != nil {
				return nil, err
			}
			p.ID = id
		}
		if err := plan.SavePlanned(s.DB, &p); err != nil {
			return nil, bad(err.Error())
		}
		return p, nil
	}
	s.handle("POST /api/planned-items", save)
	s.handle("PUT /api/planned-items/{id}", save)
	s.handle("DELETE /api/planned-items/{id}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		id, err := idParam(r, "id")
		if err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, plan.DeletePlanned(s.DB, id)
	})
	// Confirm the payments that paid it (a yearly one comes back next year
	// at what it cost).
	s.handle("POST /api/planned-items/{id}/match", func(w http.ResponseWriter, r *http.Request) (any, error) {
		id, err := idParam(r, "id")
		if err != nil {
			return nil, err
		}
		var in struct {
			TxIDs []int64 `json:"tx_ids"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		p, err := plan.Match(s.DB, id, in.TxIDs)
		if err != nil {
			return nil, bad(err.Error())
		}
		return p, nil
	})
	// Skip it (its limit goes back to the line's base) or plan it again.
	s.handle("POST /api/planned-items/{id}/status", func(w http.ResponseWriter, r *http.Request) (any, error) {
		id, err := idParam(r, "id")
		if err != nil {
			return nil, err
		}
		var in struct {
			Status string `json:"status"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		if err := plan.SetPlannedStatus(s.DB, id, in.Status); err != nil {
			return nil, bad(err.Error())
		}
		return plan.GetPlanned(s.DB, id)
	})
}

func sortPlanned(items []plan.PlannedItem) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Date != items[j].Date {
			return items[i].Date < items[j].Date
		}
		return items[i].ID < items[j].ID
	})
}
