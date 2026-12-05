package api

import (
	"net/http"
)

type H = func(w http.ResponseWriter, r *http.Request) (any, error)

func (s *Server) routes() {
	s.handle("GET /api/health", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return map[string]any{"ok": true, "version": s.Version}, nil
	})
	s.authRoutes()
	s.ledgerRoutes()
	s.wealthRoutes()
	s.planRoutes()
	s.goalRoutes()
	s.plannedRoutes()
	s.actRoutes()
	s.moreRoutes()
	s.insightRoutes()
	s.bankRoutes()
	s.ibkrRoutes()
	s.syncRoutes()
	s.aiRoutes()
	s.notifyRoutes()
	s.dataRoutes()
	s.mcpRoutes()
	s.prodSyncRoutes()
}
