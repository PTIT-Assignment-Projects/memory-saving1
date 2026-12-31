package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"kyuc/internal/contracts"
	"kyuc/internal/platform/auth"
	"kyuc/internal/platform/db"
	"kyuc/internal/platform/httpx"
	"kyuc/internal/platform/ids"
)

var (
	sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)
	idRe     = regexp.MustCompile(`^[a-z][a-z0-9_]{7,63}$`)
	mimeExt  = map[string]string{
		"image/jpeg": "jpg",
		"image/png":  "png",
		"image/webp": "webp",
	}
)

type apiUser struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
}

func toAPIUser(u AuthUser) apiUser {
	return apiUser{ID: u.ID, Email: u.Email, DisplayName: u.DisplayName}
}

func (s *Server) cookieSameSite() http.SameSite {
	if s.cfg.CookieSameSite == 0 {
		return http.SameSiteLaxMode
	}
	return s.cfg.CookieSameSite
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.cfg.CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: s.cookieSameSite(),
		MaxAge:   int(s.cfg.SessionTTL.Seconds()),
		Expires:  time.Now().Add(s.cfg.SessionTTL),
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.cfg.CookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: s.cookieSameSite(),
		MaxAge:   -1,
		Expires:  time.Unix(1, 0),
	})
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID string) (string, error) {
	token, hash := auth.NewSessionToken()
	expires := time.Now().Add(s.cfg.SessionTTL)
	if err := s.store.CreateSession(r.Context(), userID, hash, expires, r.UserAgent()); err != nil {
		return "", err
	}
	if err := s.store.CleanupSessions(r.Context()); err != nil {
		s.log.WarnContext(r.Context(), "cleanup sessions failed", "error", err.Error())
	}
	s.setSessionCookie(w, token)
	return token, nil
}

func (s *Server) handleAPILogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := httpx.DecodeJSON(r, &req, 8<<10); err != nil {
		writeDecodeError(w, err)
		return
	}
	key := clientKey(r)
	if !s.limiter.Allow(key) {
		httpx.WriteError(w, http.StatusTooManyRequests, "too_many_attempts", "too many login attempts, try again later")
		return
	}
	if strings.TrimSpace(req.Email) == "" || req.Password == "" {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_credentials", "email and password are required")
		return
	}
	user, err := s.store.Authenticate(r.Context(), req.Email, req.Password)
	if err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			s.limiter.Fail(key)
			httpx.WriteError(w, http.StatusUnauthorized, "invalid_credentials", "email or password is incorrect")
			return
		}
		s.writeDBError(w, r, err)
		return
	}
	s.limiter.Reset(key)
	token, err := s.startSession(w, r, user.ID)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"user":  apiUser{ID: user.ID, Email: user.Email, DisplayName: user.DisplayName},
		"token": token,
	})
}

func (s *Server) handleAPILogout(w http.ResponseWriter, r *http.Request) {
	if token := s.sessionToken(r); token != "" {
		if err := s.store.RevokeSession(r.Context(), auth.HashToken(token)); err != nil {
			s.log.WarnContext(r.Context(), "revoke session failed", "error", err.Error())
		}
	}
	s.clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAPIMe(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"user": toAPIUser(*u)})
}

type presignResponse struct {
	AssetID        string            `json:"asset_id"`
	UploadRequired bool              `json:"upload_required"`
	UploadURL      string            `json:"upload_url,omitempty"`
	Method         string            `json:"method,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	ExpiresAt      *time.Time        `json:"expires_at,omitempty"`
	Provider       string            `json:"provider,omitempty"`
	Asset          *contracts.Asset  `json:"asset,omitempty"`
}

func (s *Server) handlePresign(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SHA256      string `json:"sha256"`
		Filename    string `json:"filename"`
		ContentType string `json:"content_type"`
		SizeBytes   int64  `json:"size_bytes"`
	}
	if err := httpx.DecodeJSON(r, &req, 16<<10); err != nil {
		writeDecodeError(w, err)
		return
	}
	req.SHA256 = strings.ToLower(strings.TrimSpace(req.SHA256))
	req.ContentType = strings.ToLower(strings.TrimSpace(req.ContentType))
	req.Filename = truncate(strings.TrimSpace(req.Filename), 255)
	if !sha256Re.MatchString(req.SHA256) {
		s.metrics.PresignTotal.WithLabelValues("error", "none").Inc()
		httpx.WriteError(w, http.StatusBadRequest, "invalid_sha256", "sha256 must be 64 lowercase hex characters")
		return
	}
	if _, ok := mimeExt[req.ContentType]; !ok {
		s.metrics.PresignTotal.WithLabelValues("error", "none").Inc()
		httpx.WriteError(w, http.StatusBadRequest, "unsupported_mime", "content_type must be image/jpeg, image/png or image/webp")
		return
	}
	if req.SizeBytes <= 0 || req.SizeBytes > s.cfg.MaxUploadBytes {
		s.metrics.PresignTotal.WithLabelValues("error", "none").Inc()
		httpx.WriteError(w, http.StatusBadRequest, "invalid_size", fmt.Sprintf("size_bytes must be between 1 and %d", s.cfg.MaxUploadBytes))
		return
	}
	claim, err := s.catalog.ClaimAsset(r.Context(), contracts.ClaimAssetRequest{
		SHA256: req.SHA256, Mime: req.ContentType, SizeBytes: req.SizeBytes, OriginalFilename: req.Filename,
	})
	if err != nil {
		s.metrics.PresignTotal.WithLabelValues("error", "none").Inc()
		s.writeCatalogError(w, r, err)
		return
	}
	if !claim.UploadRequired {
		s.metrics.PresignTotal.WithLabelValues("existing", claim.Location.Provider).Inc()
		asset := claim.Asset
		httpx.WriteJSON(w, http.StatusOK, presignResponse{
			AssetID: asset.ID, UploadRequired: false, Provider: claim.Location.Provider, Asset: &asset,
		})
		return
	}
	provider, ok := s.providers[claim.Location.Provider]
	if !ok {
		s.log.ErrorContext(r.Context(), "provider selected by catalog is not configured in gateway", "provider", claim.Location.Provider)
		s.metrics.PresignTotal.WithLabelValues("error", claim.Location.Provider).Inc()
		httpx.WriteError(w, http.StatusServiceUnavailable, "storage_provider_unavailable", "storage provider is not configured")
		return
	}
	uploadURL, err := provider.PresignPut(r.Context(), claim.Location.ObjectKey, claim.Asset.Mime, s.cfg.PresignPutTTL)
	if err != nil {
		s.log.ErrorContext(r.Context(), "presign put failed", "error", err.Error(), "provider", provider.Name())
		s.metrics.PresignTotal.WithLabelValues("error", provider.Name()).Inc()
		httpx.WriteError(w, http.StatusServiceUnavailable, "storage_unavailable", "cannot prepare upload url")
		return
	}
	expires := time.Now().Add(s.cfg.PresignPutTTL).UTC()
	asset := claim.Asset
	s.metrics.PresignTotal.WithLabelValues("ok", provider.Name()).Inc()
	httpx.WriteJSON(w, http.StatusOK, presignResponse{
		AssetID:        asset.ID,
		UploadRequired: true,
		UploadURL:      uploadURL,
		Method:         http.MethodPut,
		Headers:        map[string]string{"Content-Type": asset.Mime},
		ExpiresAt:      &expires,
		Provider:       provider.Name(),
		Asset:          &asset,
	})
}

func (s *Server) handleComplete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "invalid asset id")
		return
	}
	got, err := s.catalog.GetAsset(r.Context(), id)
	if err != nil {
		s.metrics.CompleteTotal.WithLabelValues("error").Inc()
		s.writeCatalogError(w, r, err)
		return
	}
	asset := got.Asset
	if asset.Status == "ready" || asset.Status == "verified" {
		s.metrics.CompleteTotal.WithLabelValues("already").Inc()
		httpx.WriteJSON(w, http.StatusOK, contracts.AssetResponse{Asset: asset})
		return
	}
	var original *contracts.Location
	for i := range asset.Locations {
		if asset.Locations[i].Variant == "original" {
			original = &asset.Locations[i]
			break
		}
	}
	if original == nil {
		s.log.ErrorContext(r.Context(), "asset has no original location", "asset_id", id)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "asset is missing a storage location")
		return
	}
	provider, ok := s.providers[original.Provider]
	if !ok {
		s.log.ErrorContext(r.Context(), "provider not configured in gateway", "provider", original.Provider)
		httpx.WriteError(w, http.StatusServiceUnavailable, "storage_provider_unavailable", "storage provider is not configured")
		return
	}
	info, err := provider.Head(r.Context(), original.ObjectKey)
	if err != nil {
		s.log.WarnContext(r.Context(), "uploaded object not found on storage", "asset_id", id, "provider", provider.Name(), "error", err.Error())
		s.metrics.CompleteTotal.WithLabelValues("not_found").Inc()
		httpx.WriteError(w, http.StatusConflict, "upload_not_found", "uploaded file was not found in storage; upload it again")
		return
	}
	if info.Size <= 0 || info.Size > s.cfg.MaxUploadBytes {
		s.metrics.CompleteTotal.WithLabelValues("error").Inc()
		httpx.WriteError(w, http.StatusUnprocessableEntity, "invalid_size", "uploaded file size is out of range")
		return
	}
	done, err := s.catalog.CompleteAsset(r.Context(), id, info.Size)
	if err != nil {
		s.metrics.CompleteTotal.WithLabelValues("error").Inc()
		s.writeCatalogError(w, r, err)
		return
	}
	s.metrics.CompleteTotal.WithLabelValues("ok").Inc()
	httpx.WriteJSON(w, http.StatusOK, contracts.AssetResponse{Asset: done.Asset})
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
	dateStr := strings.TrimSpace(req.Date)
	if _, err := time.Parse("2006-01-02", dateStr); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_date", "date must be YYYY-MM-DD")
		return
	}
	req.Date = dateStr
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
	mem, err := s.catalog.CreateMemory(r.Context(), req)
	if err != nil {
		s.writeCatalogError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, contracts.MemoryResponse{Memory: mem})
}

func (s *Server) handleListMemories(w http.ResponseWriter, r *http.Request) {
	dateStr := strings.TrimSpace(r.URL.Query().Get("date"))
	if _, err := time.Parse("2006-01-02", dateStr); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_date", "query date must be YYYY-MM-DD")
		return
	}
	day, err := s.catalog.ListDay(r.Context(), dateStr)
	if err != nil {
		s.writeCatalogError(w, r, err)
		return
	}
	s.presignAssetURLs(r.Context(), day.Memories)
	httpx.WriteJSON(w, http.StatusOK, day)
}

func (s *Server) presignAssetURLs(ctx context.Context, memories []contracts.Memory) {
	for mi := range memories {
		for ai := range memories[mi].Assets {
			a := &memories[mi].Assets[ai]
			var original, thumb *contracts.Location
			for i := range a.Locations {
				l := &a.Locations[i]
				switch l.Variant {
				case "original":
					original = l
				case "thumb_640":
					thumb = l
				}
			}
			if thumb != nil {
				if u, err := s.presignGet(ctx, *thumb); err == nil {
					a.ThumbURL = u
				}
			}
			if original != nil {
				if u, err := s.presignGet(ctx, *original); err == nil {
					a.URL = u
				} else {
					s.log.WarnContext(ctx, "presign get failed", "asset_id", a.ID, "provider", original.Provider, "error", err.Error())
				}
			}
		}
	}
}

func (s *Server) presignGet(ctx context.Context, loc contracts.Location) (string, error) {
	provider, ok := s.providers[loc.Provider]
	if !ok {
		return "", fmt.Errorf("storage provider %q is not configured", loc.Provider)
	}
	return provider.PresignGet(ctx, loc.ObjectKey, s.cfg.PresignGetTTL)
}

var _ = db.IsTransient
