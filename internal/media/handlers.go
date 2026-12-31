package media

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"kyuc/internal/contracts"
	"kyuc/internal/platform/db"
	"kyuc/internal/platform/httpx"
)

type Server struct {
	cfg    Config
	store  *Store
	health *db.Health
	loop   *Loop
	log    *slog.Logger
}

func (s *Server) Routes(metricsHandler http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if s.health.Ready() {
			httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ready"})
			return
		}
		httpx.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "not_ready"})
	})
	mux.Handle("GET /metrics", metricsHandler)

	internal := http.NewServeMux()
	internal.HandleFunc("POST /internal/events", s.handleEvent)
	mux.Handle("/internal/", httpx.RequireToken(s.cfg.InternalToken)(internal))
	return mux
}

func (s *Server) handleEvent(w http.ResponseWriter, r *http.Request) {
	var ev contracts.OutboxEvent
	if err := httpx.DecodeJSON(r, &ev, 64<<10); err != nil {
		if errors.Is(err, httpx.ErrBodyTooLarge) {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "event body is too large")
			return
		}
		httpx.WriteError(w, http.StatusBadRequest, "invalid_json", "invalid JSON body")
		return
	}
	ev.ID = strings.TrimSpace(ev.ID)
	ev.Topic = strings.TrimSpace(ev.Topic)
	if ev.ID == "" || ev.Topic == "" {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_event", "id and topic are required")
		return
	}
	created, ignored, err := s.store.EnqueueEvent(r.Context(), ev)
	if err != nil {
		s.store.Observe(err)
		switch {
		case errors.Is(err, ErrBadPayload):
			httpx.WriteError(w, http.StatusBadRequest, "invalid_payload", "event payload is invalid")
		case db.IsTransient(err):
			httpx.WriteError(w, http.StatusServiceUnavailable, "unavailable", "database is warming up; retry shortly")
		default:
			s.log.ErrorContext(r.Context(), "enqueue event failed", "error", err.Error(), "event_id", ev.ID)
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal server error")
		}
		return
	}
	if created {
		s.loop.Notify()
	}
	httpx.WriteJSON(w, http.StatusAccepted, map[string]any{"status": "accepted", "created": created, "ignored": ignored})
}
