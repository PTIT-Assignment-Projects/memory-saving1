package gateway

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"kyuc/internal/platform/config"
	"kyuc/internal/platform/storage"
)

type Config struct {
	HTTPAddr         string
	DatabaseURL      string
	InternalToken    string
	CatalogURL       string
	Schema           string
	MaxDBConns       int
	PublicBaseURL    string
	FrontendURL      string
	CookieName       string
	CookieSecure     bool
	CookieSameSite   http.SameSite
	FrontendOrigins  []string
	SessionTTL       time.Duration
	MaxUploadBytes   int64
	PresignPutTTL    time.Duration
	PresignGetTTL    time.Duration
	CatalogTimeout   time.Duration
	CatalogRetries   int
	ProviderConfigs  []storage.S3Config
	TraceSampleRatio float64
	OTLPEndpoint     string
	LogLevel         string
}

func LoadConfig() (Config, error) {
	r := &config.Reader{}
	baseURL := r.String("KYUC_PUBLIC_BASE_URL", "http://localhost:8080")
	cookieSecure := r.Bool("KYUC_COOKIE_SECURE", strings.HasPrefix(strings.ToLower(baseURL), "https://"))
	frontendURL, err := parseFrontendURL(r.String("KYUC_FRONTEND_URL", "http://localhost:5173"))
	if err != nil {
		r.Fail("KYUC_FRONTEND_URL: %v", err)
	}
	origins, err := parseFrontendOrigins(r.String("KYUC_FRONTEND_ORIGINS", ""))
	if err != nil {
		r.Fail("KYUC_FRONTEND_ORIGINS: %v", err)
	}
	sameSite, err := cookieSameSiteSetting(origins, r.String("KYUC_COOKIE_SAMESITE", ""), cookieSecure)
	if err != nil {
		r.Fail("KYUC_COOKIE_SAMESITE: %v", err)
	}
	cfg := Config{
		HTTPAddr:         r.String("KYUC_HTTP_ADDR", ":8080"),
		DatabaseURL:      r.Required("KYUC_GATEWAY_DATABASE_URL"),
		InternalToken:    r.Required("KYUC_INTERNAL_TOKEN"),
		CatalogURL:       r.String("KYUC_CATALOG_URL", "http://kyuc-catalog:8080"),
		Schema:           "gateway",
		MaxDBConns:       r.Int("KYUC_DB_MAX_CONNS", 5),
		PublicBaseURL:    baseURL,
		FrontendURL:      frontendURL,
		CookieName:       r.String("KYUC_COOKIE_NAME", "kyuc_session"),
		CookieSecure:     cookieSecure,
		CookieSameSite:   sameSite,
		FrontendOrigins:  origins,
		SessionTTL:       r.Duration("KYUC_SESSION_TTL", 720*time.Hour),
		MaxUploadBytes:   r.Int64("KYUC_MAX_UPLOAD_BYTES", 25<<20),
		PresignPutTTL:    r.Duration("KYUC_PRESIGN_PUT_TTL", 10*time.Minute),
		PresignGetTTL:    r.Duration("KYUC_PRESIGN_GET_TTL", 15*time.Minute),
		CatalogTimeout:   r.Duration("KYUC_CATALOG_TIMEOUT", 2*time.Second),
		CatalogRetries:   r.Int("KYUC_CATALOG_RETRIES", 2),
		TraceSampleRatio: r.Float("KYUC_TRACE_SAMPLE_RATIO", 0.1),
		OTLPEndpoint:     r.String("OTEL_EXPORTER_OTLP_ENDPOINT", ""),
		LogLevel:         r.String("KYUC_LOG_LEVEL", "info"),
	}
	if cfg.MaxDBConns < 1 || cfg.MaxDBConns > 5 {
		r.Fail("KYUC_DB_MAX_CONNS must be between 1 and 5 (Neon Free budget)")
	}
	if cfg.MaxUploadBytes < 1 || cfg.MaxUploadBytes > 100<<20 {
		r.Fail("KYUC_MAX_UPLOAD_BYTES must be between 1 and 104857600")
	}
	if cfg.CatalogRetries < 0 || cfg.CatalogRetries > 5 {
		r.Fail("KYUC_CATALOG_RETRIES must be between 0 and 5")
	}
	for _, prefix := range []string{"b2", "r2"} {
		if sc, ok := storage.ConfigFromEnv(r, prefix); ok {
			cfg.ProviderConfigs = append(cfg.ProviderConfigs, sc)
		}
	}
	if len(cfg.ProviderConfigs) == 0 {
		r.Fail("no storage provider credentials configured (set KYUC_B2_* and/or KYUC_R2_*)")
	}
	if err := r.Err(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func parseFrontendURL(raw string) (string, error) {
	origins, err := parseFrontendOrigins(raw)
	if err != nil {
		return "", err
	}
	if len(origins) != 1 {
		return "", fmt.Errorf("must be a single URL (got %q)", raw)
	}
	return origins[0], nil
}

func parseFrontendOrigins(raw string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		u, err := url.Parse(p)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("invalid origin %q (expected scheme://host[:port])", p)
		}
		origin := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
		if !seen[origin] {
			seen[origin] = true
			out = append(out, origin)
		}
	}
	return out, nil
}

func cookieSameSiteSetting(origins []string, raw string, secure bool) (http.SameSite, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		if len(origins) > 0 {
			mode = "none"
		} else {
			mode = "lax"
		}
	}
	var sameSite http.SameSite
	switch mode {
	case "lax":
		sameSite = http.SameSiteLaxMode
	case "strict":
		sameSite = http.SameSiteStrictMode
	case "none":
		sameSite = http.SameSiteNoneMode
	default:
		return 0, fmt.Errorf("must be lax, strict or none (got %q)", raw)
	}
	if sameSite == http.SameSiteNoneMode && !secure {
		return 0, fmt.Errorf("SameSite=None requires Secure cookie; set KYUC_COOKIE_SECURE=true and serve over HTTPS")
	}
	return sameSite, nil
}
