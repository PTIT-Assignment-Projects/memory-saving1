package catalog

import (
	"strings"
	"time"

	"kyuc/internal/platform/config"
	"kyuc/internal/platform/storage"
)

type Config struct {
	HTTPAddr           string
	DatabaseURL        string
	InternalToken      string
	WorkerURL          string
	Schema             string
	MaxDBConns         int
	OutboxBatchSize    int
	OutboxIdleFallback time.Duration
	Providers          []storage.ProviderSpec
	SoftCap            float64
	TraceSampleRatio   float64
	OTLPEndpoint       string
	LogLevel           string
}

func LoadConfig() (Config, error) {
	r := &config.Reader{}
	cfg := Config{
		HTTPAddr:           r.String("KYUC_HTTP_ADDR", ":8080"),
		DatabaseURL:        r.Required("KYUC_CATALOG_DATABASE_URL"),
		InternalToken:      r.Required("KYUC_INTERNAL_TOKEN"),
		WorkerURL:          r.String("KYUC_WORKER_URL", "http://kyuc-worker:8080"),
		Schema:             "catalog",
		MaxDBConns:         r.Int("KYUC_DB_MAX_CONNS", 5),
		OutboxBatchSize:    r.Int("KYUC_OUTBOX_BATCH_SIZE", 5),
		OutboxIdleFallback: r.Duration("KYUC_OUTBOX_IDLE_FALLBACK", 10*time.Minute),
		SoftCap:            r.Float("KYUC_STORAGE_SOFT_CAP", 0.9),
		TraceSampleRatio:   r.Float("KYUC_TRACE_SAMPLE_RATIO", 0.1),
		OTLPEndpoint:       r.String("OTEL_EXPORTER_OTLP_ENDPOINT", ""),
		LogLevel:           r.String("KYUC_LOG_LEVEL", "info"),
	}
	if cfg.OutboxBatchSize < 1 {
		cfg.OutboxBatchSize = 1
	}
	if cfg.OutboxBatchSize > 20 {
		cfg.OutboxBatchSize = 20
	}
	if cfg.MaxDBConns < 1 || cfg.MaxDBConns > 5 {
		r.Fail("KYUC_DB_MAX_CONNS must be between 1 and 5 (Neon Free budget)")
	}

	providerList := r.String("KYUC_STORAGE_PROVIDERS", "b2")
	seen := map[string]bool{}
	for _, raw := range strings.Split(providerList, ",") {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		up := strings.ToUpper(name)
		bucket := r.String("KYUC_"+up+"_BUCKET", "")
		quota := r.Int64("KYUC_"+up+"_QUOTA_BYTES", 0)
		if bucket == "" || quota <= 0 {
			r.Fail("storage provider %q is listed in KYUC_STORAGE_PROVIDERS but KYUC_%s_BUCKET / KYUC_%s_QUOTA_BYTES is missing", name, up, up)
			continue
		}
		cfg.Providers = append(cfg.Providers, storage.ProviderSpec{Name: name, Bucket: bucket, QuotaBytes: quota})
	}
	if len(cfg.Providers) == 0 {
		r.Fail("at least one storage provider must be configured")
	}
	if err := r.Err(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}
