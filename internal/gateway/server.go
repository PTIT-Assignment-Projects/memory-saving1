package gateway

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"kyuc/internal/platform/auth"
	"kyuc/internal/platform/db"
	"kyuc/internal/platform/httpx"
	"kyuc/internal/platform/storage"
)

type ctxKey int

const userKey ctxKey = iota

type AuthUser struct {
	ID          string
	Email       string
	DisplayName string
}

type Server struct {
	cfg       Config
	store     *Store
	catalog   *CatalogClient
	providers map[string]storage.Provider
	health    *db.Health
	metrics   *Metrics
	log       *slog.Logger
	version   string
	limiter   *loginLimiter
}

func NewServer(cfg Config, store *Store, catalog *CatalogClient, providers map[string]storage.Provider, health *db.Health, metrics *Metrics, log *slog.Logger, version string) *Server {
	return &Server{
		cfg: cfg, store: store, catalog: catalog, providers: providers, health: health,
		metrics: metrics, log: log, version: version, limiter: newLoginLimiter(10, 5*time.Minute),
	}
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

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, s.cfg.FrontendURL, http.StatusFound)
	})

	mux.HandleFunc("POST /api/v1/auth/login", s.handleAPILogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.requireAPI(s.handleAPILogout))
	mux.HandleFunc("GET /api/v1/auth/me", s.requireAPI(s.handleAPIMe))
	mux.HandleFunc("POST /api/v1/assets/presign", s.requireAPI(s.handlePresign))
	mux.HandleFunc("POST /api/v1/assets/{id}/complete", s.requireAPI(s.handleComplete))
	mux.HandleFunc("POST /api/v1/memories", s.requireAPI(s.handleCreateMemory))
	mux.HandleFunc("GET /api/v1/memories", s.requireAPI(s.handleListMemories))

	return corsHandler(s.cfg.FrontendOrigins, mux)
}

func (s *Server) sessionToken(r *http.Request) string {
	if c, err := r.Cookie(s.cfg.CookieName); err == nil && c.Value != "" {
		return c.Value
	}
	if h := r.Header.Get("Authorization"); len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func (s *Server) authenticate(r *http.Request) (AuthUser, error) {
	token := s.sessionToken(r)
	if token == "" {
		return AuthUser{}, ErrInvalidSession
	}
	su, err := s.store.SessionUser(r.Context(), auth.HashToken(token))
	if err != nil {
		s.store.Observe(err)
		return AuthUser{}, err
	}
	return AuthUser{ID: su.UserID, Email: su.Email, DisplayName: su.DisplayName}, nil
}

func (s *Server) currentUser(r *http.Request) *AuthUser {
	u, _ := r.Context().Value(userKey).(*AuthUser)
	return u
}

func (s *Server) requireAPI(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, err := s.authenticate(r)
		if err != nil {
			if errors.Is(err, ErrInvalidSession) {
				httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "login required")
				return
			}
			s.writeDBError(w, r, err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userKey, &u)))
	}
}

func (s *Server) writeDBError(w http.ResponseWriter, r *http.Request, err error) {
	s.store.Observe(err)
	if db.IsTransient(err) {
		httpx.WriteError(w, http.StatusServiceUnavailable, "unavailable", "database is warming up; retry shortly")
		return
	}
	s.log.ErrorContext(r.Context(), "gateway database error", "error", err.Error(), "path", r.URL.Path)
	httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal server error")
}

func (s *Server) writeCatalogError(w http.ResponseWriter, r *http.Request, err error) {
	status := httpx.StatusOf(err)
	if errors.Is(err, httpx.ErrCircuitOpen) || db.IsTransient(err) || status == 0 || status >= 500 {
		if status == 0 {
			s.log.WarnContext(r.Context(), "catalog unreachable", "error", err.Error(), "path", r.URL.Path)
		}
		httpx.WriteError(w, http.StatusServiceUnavailable, "unavailable", "catalog service is temporarily unavailable")
		return
	}
	code := httpx.CodeOf(err)
	message := httpx.MessageOf(err)
	switch status {
	case http.StatusBadRequest:
		httpx.WriteError(w, http.StatusBadRequest, code, message)
	case http.StatusNotFound:
		httpx.WriteError(w, http.StatusNotFound, "not_found", "resource not found")
	case http.StatusConflict:
		if code == "" {
			code = "conflict"
		}
		httpx.WriteError(w, http.StatusConflict, code, message)
	case http.StatusTooManyRequests:
		httpx.WriteError(w, http.StatusTooManyRequests, "rate_limited", "too many requests")
	default:
		s.log.ErrorContext(r.Context(), "unexpected catalog response", "status", status, "error", err.Error())
		httpx.WriteError(w, http.StatusBadGateway, "upstream_error", "unexpected upstream response")
	}
}

func clientKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func writeDecodeError(w http.ResponseWriter, err error) {
	if errors.Is(err, httpx.ErrBodyTooLarge) {
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body is too large")
		return
	}
	httpx.WriteError(w, http.StatusBadRequest, "invalid_json", "invalid JSON body")
}
