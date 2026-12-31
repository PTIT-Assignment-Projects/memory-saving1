package catalog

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

// Run khởi động catalog service: HTTP nội bộ, outbox dispatcher và health probe.
func Run(ctx context.Context, version string) error {
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}
	log := logging.New("catalog", version, cfg.LogLevel)
	tel, err := telemetry.Setup(ctx, telemetry.Config{
		Service: "catalog", Version: version, SampleRatio: cfg.TraceSampleRatio, OTLPEndpoint: cfg.OTLPEndpoint, Log: log,
	})
	if err != nil {
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tel.Shutdown(shutdownCtx)
	}()

	router, err := storage.NewRouter(cfg.Providers, cfg.SoftCap)
	if err != nil {
		return err
	}
	dbMetrics := db.NewMetrics(tel.Registry)
	metrics := NewMetrics(tel.Registry, cfg.Providers)

	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.Schema, cfg.MaxDBConns)
	if err != nil {
		return err
	}
	defer pool.Close()

	health := db.NewHealth("catalog", pool, dbMetrics, log)
	health.Start(ctx)

	store := NewStore(pool, router, metrics, health, log)
	dispatcher := NewOutboxDispatcher(store, cfg.WorkerURL, cfg.InternalToken, metrics, log, cfg.OutboxIdleFallback, cfg.OutboxBatchSize)
	store.SetOutboxNotifier(dispatcher.Notify)
	go dispatcher.Run(ctx)

	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			if health.Ready() {
				store.RefreshStorageUsage(ctx)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	srv := &Server{cfg: cfg, store: store, health: health, log: log}
	handler := httpx.Middleware("catalog", tel.HTTP, log, srv.Routes(tel.MetricsHandler(), nil))
	httpSrv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("catalog listening", "addr", cfg.HTTPAddr)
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
