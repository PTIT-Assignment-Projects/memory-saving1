package media

import (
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
	IdleFallback     time.Duration
	WorkerID         string
	Timezone         string
	ProviderConfigs  []storage.S3Config
	TraceSampleRatio float64
	OTLPEndpoint     string
	LogLevel         string
}

func LoadConfig() (Config, error) {
	r := &config.Reader{}
	cfg := Config{
		HTTPAddr:         r.String("KYUC_HTTP_ADDR", ":8080"),
		DatabaseURL:      r.Required("KYUC_MEDIA_DATABASE_URL"),
		InternalToken:    r.Required("KYUC_INTERNAL_TOKEN"),
		CatalogURL:       r.String("KYUC_CATALOG_URL", "http://kyuc-catalog:8080"),
		Schema:           "media",
		MaxDBConns:       r.Int("KYUC_DB_MAX_CONNS", 5),
		IdleFallback:     r.Duration("KYUC_WORKER_IDLE_FALLBACK", 10*time.Minute),
		WorkerID:         r.String("KYUC_WORKER_ID", ""),
		Timezone:         r.String("KYUC_TIMEZONE", "Asia/Ho_Chi_Minh"),
		TraceSampleRatio: r.Float("KYUC_TRACE_SAMPLE_RATIO", 0.1),
		OTLPEndpoint:     r.String("OTEL_EXPORTER_OTLP_ENDPOINT", ""),
		LogLevel:         r.String("KYUC_LOG_LEVEL", "info"),
	}
	if cfg.MaxDBConns < 1 || cfg.MaxDBConns > 5 {
		r.Fail("KYUC_DB_MAX_CONNS must be between 1 and 5 (Neon Free budget)")
	}
	if cfg.IdleFallback < 6*time.Minute {
		cfg.IdleFallback = 10 * time.Minute
	}
	if _, err := time.LoadLocation(cfg.Timezone); err != nil {
		r.Fail("KYUC_TIMEZONE %q is invalid: %v", cfg.Timezone, err)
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
