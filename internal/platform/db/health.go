package db

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

type Metrics struct {
	ConnectDuration *prometheus.HistogramVec
	Pings           *prometheus.CounterVec
}

func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		ConnectDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: "kyuc", Subsystem: "db", Name: "connect_duration_seconds",
			Help:    "Thời gian kết nối + ping DB (chỉ báo cold start của Neon).",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10, 20},
		}, []string{"service", "result"}),
		Pings: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "kyuc", Subsystem: "db", Name: "pings_total",
			Help: "Số lần ping DB do health probe thực hiện (chỉ ping khi chưa ready hoặc vừa lỗi).",
		}, []string{"service", "result"}),
	}
	reg.MustRegister(m.ConnectDuration, m.Pings)
	return m
}

// Health theo dõi DB ready mà không ping định kỳ khi đã sẵn sàng, để Neon scale-to-zero được.
// Chỉ ping khi: khởi động, hoặc sau khi một query thật gặp lỗi transient.
type Health struct {
	service string
	pool    *pgxpool.Pool
	metrics *Metrics
	log     *slog.Logger

	ready   atomic.Bool
	wake    chan struct{}
	started atomic.Bool
	once    sync.Once
}

func NewHealth(service string, pool *pgxpool.Pool, metrics *Metrics, log *slog.Logger) *Health {
	return &Health{
		service: service,
		pool:    pool,
		metrics: metrics,
		log:     log,
		wake:    make(chan struct{}, 1),
	}
}

// Start chạy goroutine probe cho tới khi DB ready lần đầu, sau đó ngủ tới khi bị đánh thức.
func (h *Health) Start(ctx context.Context) {
	if !h.started.CompareAndSwap(false, true) {
		return
	}
	go h.loop(ctx)
}

func (h *Health) loop(ctx context.Context) {
	delay := 500 * time.Millisecond
	for {
		if h.ready.Load() {
			select {
			case <-ctx.Done():
				return
			case <-h.wake:
				continue
			}
		}
		pingCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		start := time.Now()
		err := h.pool.Ping(pingCtx)
		cancel()
		result := "ok"
		if err != nil {
			result = "error"
		}
		h.metrics.ConnectDuration.WithLabelValues(h.service, result).Observe(time.Since(start).Seconds())
		h.metrics.Pings.WithLabelValues(h.service, result).Inc()
		if err == nil {
			h.ready.Store(true)
			delay = 500 * time.Millisecond
			continue
		}
		h.log.Warn("database not ready", "error", err.Error())
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		if delay < 5*time.Second {
			delay *= 2
			if delay > 5*time.Second {
				delay = 5 * time.Second
			}
		}
	}
}

func (h *Health) Ready() bool { return h.ready.Load() }

// Observe gọi sau mỗi query lỗi: nếu lỗi transient, đánh dấu chưa ready và thức probe dậy.
func (h *Health) Observe(err error) {
	if err == nil || !IsTransient(err) {
		return
	}
	if h.ready.Swap(false) {
		select {
		case h.wake <- struct{}{}:
		default:
		}
	}
}
