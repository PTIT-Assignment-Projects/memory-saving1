package catalog

import (
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"kyuc/internal/contracts"
	"kyuc/internal/platform/db"
	"kyuc/internal/platform/httpx"
	"kyuc/internal/platform/ids"
	"kyuc/internal/platform/storage"
)

const (
	maxClaimBodyBytes = 16 << 10
	maxAssetBytes     = 100 << 20
)

var (
	sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// idRe cho phép ID do gateway/client sinh (mem_..., ast_...) và ID nội bộ.
	idRe = regexp.MustCompile(`^[a-z][a-z0-9_]{7,63}$`)
	// Mime ảnh hỗ trợ ở M1: các định dạng decode được bằng stdlib/x/image.
	mimeToExt = map[string]string{
		"image/jpeg": "jpg",
		"image/png":  "png",
		"image/webp": "webp",
	}
)

type Server struct {
	cfg    Config
	store  *Store
	health *db.Health
	log    *slog.Logger
}

func (s *Server) Routes(metricsHandler http.Handler, wrap func(http.Handler) http.Handler) http.Handler {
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
	internal.HandleFunc("POST /internal/assets/claim", s.handleClaimAsset)
	internal.HandleFunc("GET /internal/assets/{id}", s.handleGetAsset)
	internal.HandleFunc("POST /internal/assets/{id}/complete", s.handleCompleteAsset)
	internal.HandleFunc("PATCH /internal/assets/{id}/verification", s.handleVerifyAsset)
	internal.HandleFunc("POST /internal/memories", s.handleCreateMemory)
	internal.HandleFunc("GET /internal/memories", s.handleListDay)
	mux.Handle("/internal/", httpx.RequireToken(s.cfg.InternalToken)(internal))
	if wrap != nil {
		return wrap(mux)
	}
	return mux
}

func (s *Server) handleClaimAsset(w http.ResponseWriter, r *http.Request) {
	var req contracts.ClaimAssetRequest
	if err := httpx.DecodeJSON(r, &req, maxClaimBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}
	req.SHA256 = strings.ToLower(strings.TrimSpace(req.SHA256))
	req.Mime = strings.ToLower(strings.TrimSpace(req.Mime))
	req.OriginalFilename = truncate(strings.TrimSpace(req.OriginalFilename), 255)
	if !sha256Re.MatchString(req.SHA256) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_sha256", "sha256 must be 64 lowercase hex characters")
		return
	}
	ext, ok := mimeToExt[req.Mime]
	if !ok {
		httpx.WriteError(w, http.StatusBadRequest, "unsupported_mime", "content_type must be image/jpeg, image/png or image/webp")
		return
	}
	if req.SizeBytes <= 0 || req.SizeBytes > maxAssetBytes {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_size", "size_bytes must be between 1 and 104857600")
		return
	}
	resp, err := s.store.ClaimAsset(r.Context(), req, ext)
	if err != nil {
		s.writeStoreError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetAsset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "invalid asset id")
		return
	}
	resp, err := s.store.GetAsset(r.Context(), id)
	if err != nil {
		s.writeStoreError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCompleteAsset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "invalid asset id")
		return
	}
	var req contracts.CompleteAssetRequest
	if err := httpx.DecodeJSON(r, &req, maxClaimBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.SizeBytes <= 0 || req.SizeBytes > maxAssetBytes {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_size", "size_bytes must be between 1 and 104857600")
		return
	}
	resp, err := s.store.CompleteAsset(r.Context(), id, req.SizeBytes)
	if err != nil {
		s.writeStoreError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func (s *Server) handleVerifyAsset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "invalid asset id")
		return
	}
	var req contracts.VerificationRequest
	if err := httpx.DecodeJSON(r, &req, maxClaimBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}
	req.Camera = truncate(strings.TrimSpace(req.Camera), 120)
	req.Error = truncate(strings.TrimSpace(req.Error), 500)
	if req.Width < 0 || req.Height < 0 || req.Width > 100000 || req.Height > 100000 {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_dimensions", "width/height out of range")
		return
	}
	if (req.GPSLat == nil) != (req.GPSLon == nil) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_gps", "gps_lat and gps_lon must be provided together")
		return
	}
	if req.GPSLat != nil && (*req.GPSLat < -90 || *req.GPSLat > 90 || *req.GPSLon < -180 || *req.GPSLon > 180) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_gps", "gps coordinates out of range")
		return
	}
	resp, err := s.store.SetAssetVerification(r.Context(), id, req)
	if err != nil {
		s.writeStoreError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCreateMemory(w http.ResponseWriter, r *http.Request) {
	var req contracts.CreateMemoryRequest
	if err := httpx.DecodeJSON(r, &req, 64<<10); err != nil {
		writeDecodeError(w, err)
		return
	}
	req.ID = strings.TrimSpace(req.ID)
	if req.ID == "" {
		req.ID = ids.New("mem")
	}
	if !idRe.MatchString(req.ID) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "invalid memory id")
		return
	}
	date, err := time.Parse("2006-01-02", strings.TrimSpace(req.Date))
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_date", "date must be YYYY-MM-DD")
		return
	}
	req.Note = strings.TrimSpace(req.Note)
	req.Place = strings.TrimSpace(req.Place)
	if len([]rune(req.Note)) > 5000 {
		httpx.WriteError(w, http.StatusBadRequest, "note_too_long", "note must be at most 5000 characters")
		return
	}
	if len([]rune(req.Place)) > 160 {
		httpx.WriteError(w, http.StatusBadRequest, "place_too_long", "place must be at most 160 characters")
		return
	}
	if len(req.People) > 20 || len(req.Tags) > 20 || len(req.AssetIDs) > 10 {
		httpx.WriteError(w, http.StatusBadRequest, "too_many_items", "at most 10 assets, 20 people and 20 tags per memory")
		return
	}
	for _, p := range req.People {
		if len([]rune(strings.TrimSpace(p))) > 120 {
			httpx.WriteError(w, http.StatusBadRequest, "person_too_long", "person name must be at most 120 characters")
			return
		}
	}
	for _, t := range req.Tags {
		if len([]rune(strings.TrimSpace(t))) > 60 {
			httpx.WriteError(w, http.StatusBadRequest, "tag_too_long", "tag must be at most 60 characters")
			return
		}
	}
	for _, aid := range req.AssetIDs {
		if !idRe.MatchString(aid) {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_asset_id", "invalid asset id in asset_ids")
			return
		}
	}
	mem, err := s.store.CreateMemory(r.Context(), CreateMemoryInput{
		ID: req.ID, Date: date, Note: req.Note, Place: req.Place,
		People: req.People, Tags: req.Tags, AssetIDs: req.AssetIDs,
	})
	if err != nil {
		s.writeStoreError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, contracts.MemoryResponse{Memory: mem})
}

func (s *Server) handleListDay(w http.ResponseWriter, r *http.Request) {
	dateStr := strings.TrimSpace(r.URL.Query().Get("date"))
	date, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_date", "query date must be YYYY-MM-DD")
		return
	}
	day, err := s.store.ListDay(r.Context(), date)
	if err != nil {
		s.writeStoreError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, day)
}

func (s *Server) writeStoreError(w http.ResponseWriter, r *http.Request, err error) {
	s.store.Observe(err)
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrAssetNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "resource not found")
	case errors.Is(err, ErrAssetNotReady):
		httpx.WriteError(w, http.StatusConflict, "asset_not_ready", "asset upload has not completed yet")
	case errors.Is(err, ErrMimeConflict):
		httpx.WriteError(w, http.StatusConflict, "mime_conflict", "sha256 already registered with a different content type")
	case errors.Is(err, storage.ErrNoSpace):
		httpx.WriteError(w, http.StatusConflict, "storage_full", "all configured storage providers are at their quota")
	case db.IsTransient(err):
		httpx.WriteError(w, http.StatusServiceUnavailable, "unavailable", "database is warming up; retry shortly")
	default:
		s.log.ErrorContext(r.Context(), "catalog request failed", "error", err.Error(), "path", r.URL.Path)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal server error")
	}
}

func writeDecodeError(w http.ResponseWriter, err error) {
	if errors.Is(err, httpx.ErrBodyTooLarge) {
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body is too large")
		return
	}
	httpx.WriteError(w, http.StatusBadRequest, "invalid_json", "invalid JSON body")
}
