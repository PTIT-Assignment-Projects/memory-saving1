// Package searchbackup là service thứ tư (M5): backup catalog, kiểm tra khôi phục,
// cảnh báo hạn mức storage và tìm kiếm. Ở M1 service chỉ chạy health/metrics + migration
// để sẵn sàng cho M5 mà không tiêu tốn thêm RAM đáng kể.
package searchbackup

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"kyuc/internal/platform/config"
	"kyuc/internal/platform/db"
	"kyuc/internal/platform/httpx"
	"kyuc/internal/platform/logging"
	"kyuc/internal/platform/telemetry"
)

type Config struct {
	HTTPAddr         string
	DatabaseURL      string
	Schema           string
	MaxDBConns       int
	TraceSampleRatio float64
	OTLPEndpoint     string
	LogLevel         string
}

func LoadConfig() (Config, error) {
	r := &config.Reader{}
	cfg := Config{
		HTTPAddr:         r.String("KYUC_HTTP_ADDR", ":8080"),
		DatabaseURL:      r.Required("KYUC_SEARCH_BACKUP_DATABASE_URL"),
		Schema:           "search_backup",
		MaxDBConns:       r.Int("KYUC_DB_MAX_CONNS", 5),
		TraceSampleRatio: r.Float("KYUC_TRACE_SAMPLE_RATIO", 0.1),
		OTLPEndpoint:     r.String("OTEL_EXPORTER_OTLP_ENDPOINT", ""),
		LogLevel:         r.String("KYUC_LOG_LEVEL", "info"),
	}
	if cfg.MaxDBConns < 1 || cfg.MaxDBConns > 5 {
		r.Fail("KYUC_DB_MAX_CONNS must be between 1 and 5 (Neon Free budget)")
	}
	if err := r.Err(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func Run(ctx context.Context, version string) error {
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}
	log := logging.New("search-backup", version, cfg.LogLevel)
	tel, err := telemetry.Setup(ctx, telemetry.Config{
		Service: "search-backup", Version: version, SampleRatio: cfg.TraceSampleRatio, OTLPEndpoint: cfg.OTLPEndpoint, Log: log,
	})
	if err != nil {
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tel.Shutdown(shutdownCtx)
	}()

	dbMetrics := db.NewMetrics(tel.Registry)
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.Schema, cfg.MaxDBConns)
	if err != nil {
		return err
	}
	defer pool.Close()
	health := db.NewHealth("search-backup", pool, dbMetrics, log)
	health.Start(ctx)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if health.Ready() {
			httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ready"})
			return
		}
		httpx.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "not_ready"})
	})
	mux.Handle("GET /metrics", tel.MetricsHandler())

	httpSrv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           httpx.Middleware("search-backup", tel.HTTP, log, mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("search-backup listening", "addr", cfg.HTTPAddr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	select {
	case <-ctx.Done():
	case err := <-errCh:
		return err
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return httpSrv.Shutdown(shutdownCtx)
}
