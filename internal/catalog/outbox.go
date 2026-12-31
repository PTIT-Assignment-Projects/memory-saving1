package catalog

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"kyuc/internal/contracts"
	"kyuc/internal/platform/httpx"
)

// OutboxDispatcher đẩy event từ bảng outbox sang media-worker qua HTTP.
// Khi không còn event, dispatcher ngủ tới khi được Notify (sau khi commit) hoặc
// hết idleFallback (mặc định 10 phút, dài hơn ngưỡng scale-to-zero 5 phút của Neon).
type OutboxDispatcher struct {
	store        *Store
	client       *httpx.Client
	metrics      *Metrics
	log          *slog.Logger
	idleFallback time.Duration
	batchSize    int
	notify       chan struct{}
}

func NewOutboxDispatcher(store *Store, workerURL, token string, metrics *Metrics, log *slog.Logger, idleFallback time.Duration, batchSize int) *OutboxDispatcher {
	if idleFallback < 6*time.Minute {
		idleFallback = 10 * time.Minute
	}
	if batchSize < 1 {
		batchSize = 5
	}
	return &OutboxDispatcher{
		store:        store,
		client:       httpx.NewClient("media-worker", workerURL, token, 3*time.Second, 1, nil),
		metrics:      metrics,
		log:          log,
		idleFallback: idleFallback,
		batchSize:    batchSize,
		notify:       make(chan struct{}, 1),
	}
}

func (d *OutboxDispatcher) Notify() {
	select {
	case d.notify <- struct{}{}:
	default:
	}
}

func (d *OutboxDispatcher) Run(ctx context.Context) {
	d.log.Info("outbox dispatcher started", "idle_fallback", d.idleFallback.String(), "batch_size", d.batchSize)
	timer := time.NewTimer(10 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.notify:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
		wait := d.drain(ctx)
		if ctx.Err() != nil {
			return
		}
		timer.Reset(wait)
	}
}

func (d *OutboxDispatcher) drain(ctx context.Context) time.Duration {
	for {
		if ctx.Err() != nil {
			return d.idleFallback
		}
		pending, next, processed, err := d.store.ProcessOutboxBatch(ctx, d.batchSize, d.deliver)
		if err != nil {
			d.store.Observe(err)
			d.log.Warn("outbox batch failed", "error", err.Error())
			return 5 * time.Second
		}
		if processed >= d.batchSize {
			continue
		}
		if pending == 0 || next == nil {
			return d.idleFallback
		}
		wait := time.Until(*next)
		if wait < 200*time.Millisecond {
			wait = 200 * time.Millisecond
		}
		if wait > d.idleFallback {
			wait = d.idleFallback
		}
		return wait
	}
}

func (d *OutboxDispatcher) deliver(ctx context.Context, ev contracts.OutboxEvent) error {
	return d.client.DoJSON(ctx, http.MethodPost, "/internal/events", ev, nil)
}
