package gateway

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"kyuc/internal/platform/db"
	"kyuc/internal/platform/httpx"
	"kyuc/internal/platform/logging"
	"kyuc/internal/platform/storage"
	"kyuc/internal/platform/telemetry"
)

// Run khởi động api/gateway: REST API, auth và presigned upload.
func Run(ctx context.Context, version string) error {
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}
	log := logging.New("api", version, cfg.LogLevel)
	tel, err := telemetry.Setup(ctx, telemetry.Config{
		Service: "api", Version: version, SampleRatio: cfg.TraceSampleRatio, OTLPEndpoint: cfg.OTLPEndpoint, Log: log,
	})
	if err != nil {
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tel.Shutdown(shutdownCtx)
	}()

	providers := map[string]storage.Provider{}
	for _, sc := range cfg.ProviderConfigs {
		p, err := storage.NewS3(ctx, sc)
		if err != nil {
			return err
		}
		providers[sc.Name] = p
	}

	dbMetrics := db.NewMetrics(tel.Registry)
	metrics := NewMetrics(tel.Registry)
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.Schema, cfg.MaxDBConns)
	if err != nil {
		return err
	}
	defer pool.Close()
	health := db.NewHealth("api", pool, dbMetrics, log)
	health.Start(ctx)

	store := NewStore(pool, health, log)
	catalog := NewCatalogClient(cfg.CatalogURL, cfg.InternalToken, cfg.CatalogTimeout, cfg.CatalogRetries)
	srv := NewServer(cfg, store, catalog, providers, health, metrics, log, version)

	handler := httpx.Middleware("api", tel.HTTP, log, httpx.SecurityHeaders("")(srv.Routes(tel.MetricsHandler())))
	httpSrv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("api listening", "addr", cfg.HTTPAddr, "public_base_url", cfg.PublicBaseURL, "frontend_url", cfg.FrontendURL)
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
