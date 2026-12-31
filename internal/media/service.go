package media

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"time"

	"kyuc/internal/platform/db"
	"kyuc/internal/platform/httpx"
	"kyuc/internal/platform/ids"
	"kyuc/internal/platform/logging"
	"kyuc/internal/platform/storage"
	"kyuc/internal/platform/telemetry"
)

// Run khởi động media-worker: HTTP nhận event nội bộ + health/metrics và loop xử lý job.
func Run(ctx context.Context, version string) error {
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}
	log := logging.New("media-worker", version, cfg.LogLevel)
	tel, err := telemetry.Setup(ctx, telemetry.Config{
		Service: "media-worker", Version: version, SampleRatio: cfg.TraceSampleRatio, OTLPEndpoint: cfg.OTLPEndpoint, Log: log,
	})
	if err != nil {
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tel.Shutdown(shutdownCtx)
	}()

	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		return err
	}
	providers := map[string]storage.Provider{}
	for _, sc := range cfg.ProviderConfigs {
		p, err := storage.NewS3(ctx, sc)
		if err != nil {
			return err
		}
		providers[sc.Name] = p
	}

	workerID := cfg.WorkerID
	if workerID == "" {
		host, _ := os.Hostname()
		workerID = host + "-" + ids.New("")[:8]
	}

	dbMetrics := db.NewMetrics(tel.Registry)
	metrics := NewMetrics(tel.Registry)
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.Schema, cfg.MaxDBConns)
	if err != nil {
		return err
	}
	defer pool.Close()

	health := db.NewHealth("media-worker", pool, dbMetrics, log)
	health.Start(ctx)

	store := NewStore(pool, metrics, health, log)
	catalogClient := httpx.NewClient("catalog", cfg.CatalogURL, cfg.InternalToken, 3*time.Second, 2, nil)
	proc := NewProcessor(providers, catalogClient, loc, log)
	loop := NewLoop(store, proc, metrics, log, workerID, cfg.IdleFallback)
	go loop.Run(ctx)

	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			if health.Ready() {
				store.RefreshCounts(ctx)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	srv := &Server{cfg: cfg, store: store, health: health, loop: loop, log: log}
	handler := httpx.Middleware("media-worker", tel.HTTP, log, srv.Routes(tel.MetricsHandler()))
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
		log.Info("media-worker listening", "addr", cfg.HTTPAddr, "worker_id", workerID)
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
