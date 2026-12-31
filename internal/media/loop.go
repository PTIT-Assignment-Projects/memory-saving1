package media

import (
	"context"
	"log/slog"
	"time"

	"kyuc/internal/media/db"
)

// Loop là worker loop: claim job bằng SELECT ... FOR UPDATE SKIP LOCKED, xử lý tuần tự
// (giữ RAM thấp), retry backoff và dead-letter sau max_attempts. Khi hàng đợi rỗng,
// loop ngủ tới khi được Notify hoặc hết idleFallback để Neon có thể scale-to-zero.
type Loop struct {
	store        *Store
	proc         *Processor
	metrics      *Metrics
	log          *slog.Logger
	workerID     string
	idleFallback time.Duration
	notify       chan struct{}
}

func NewLoop(store *Store, proc *Processor, metrics *Metrics, log *slog.Logger, workerID string, idleFallback time.Duration) *Loop {
	return &Loop{
		store: store, proc: proc, metrics: metrics, log: log,
		workerID: workerID, idleFallback: idleFallback, notify: make(chan struct{}, 1),
	}
}

func (l *Loop) Notify() {
	select {
	case l.notify <- struct{}{}:
	default:
	}
}

func (l *Loop) Run(ctx context.Context) {
	l.log.Info("worker loop started", "worker_id", l.workerID, "idle_fallback", l.idleFallback.String())
	timer := time.NewTimer(10 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-l.notify:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
		wait := l.drain(ctx)
		if ctx.Err() != nil {
			return
		}
		timer.Reset(wait)
	}
}

func (l *Loop) drain(ctx context.Context) time.Duration {
	if n, err := l.store.RequeueStale(ctx); err != nil {
		l.store.Observe(err)
		l.log.Warn("requeue stale jobs failed", "error", err.Error())
		return 5 * time.Second
	} else if n > 0 {
		l.log.Warn("requeued stale running jobs", "count", n)
	}
	for {
		if ctx.Err() != nil {
			return l.idleFallback
		}
		job, ok, err := l.store.ClaimJob(ctx, l.workerID)
		if err != nil {
			l.store.Observe(err)
			l.log.Warn("claim job failed", "error", err.Error())
			return 5 * time.Second
		}
		if !ok {
			break
		}
		l.handleJob(ctx, job)
	}
	l.store.RefreshCounts(ctx)
	next, err := l.store.NextRunAt(ctx)
	if err != nil {
		l.store.Observe(err)
		l.log.Warn("query next run failed", "error", err.Error())
		return 5 * time.Second
	}
	if next != nil {
		wait := time.Until(*next)
		if wait < 200*time.Millisecond {
			wait = 200 * time.Millisecond
		}
		if wait > l.idleFallback {
			wait = l.idleFallback
		}
		return wait
	}
	return l.idleFallback
}

func (l *Loop) handleJob(ctx context.Context, job mediadb.Job) {
	startedAt := time.Now()
	attemptID, err := l.store.StartAttempt(ctx, job.ID, job.Attempts, startedAt)
	if err != nil {
		l.store.Observe(err)
		l.log.Warn("start job attempt failed", "job_id", job.ID, "error", err.Error())
	}

	runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	procErr := l.proc.Process(runCtx, job)
	cancel()
	dur := time.Since(startedAt)

	errMsg := ""
	if procErr != nil {
		errMsg = procErr.Error()
	}

	// Luôn ghi trạng thái job bằng context riêng để không mất kết quả khi pod nhận SIGTERM.
	dbCtx, dbCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer dbCancel()
	if attemptID != 0 {
		if err := l.store.FinishAttempt(dbCtx, attemptID, errMsg); err != nil {
			l.store.Observe(err)
		}
	}

	result := "ok"
	switch {
	case procErr == nil:
		if err := l.store.CompleteJob(dbCtx, job.ID); err != nil {
			l.store.Observe(err)
			l.log.Error("complete job failed", "job_id", job.ID, "error", err.Error())
			return
		}
	case isPermanent(procErr) || job.Attempts >= job.MaxAttempts:
		result = "dead"
		if err := l.store.DeadJob(dbCtx, job.ID, errMsg); err != nil {
			l.store.Observe(err)
		}
		l.log.ErrorContext(ctx, "job dead-lettered",
			"job_id", job.ID, "kind", job.Kind, "attempts", job.Attempts, "error", errMsg)
	default:
		result = "retry"
		runAt := time.Now().Add(jobBackoff(int(job.Attempts)))
		if err := l.store.RetryJob(dbCtx, job.ID, runAt, errMsg); err != nil {
			l.store.Observe(err)
		}
		l.log.WarnContext(ctx, "job failed, scheduled retry",
			"job_id", job.ID, "kind", job.Kind, "attempts", job.Attempts, "run_at", runAt.UTC().Format(time.RFC3339), "error", errMsg)
	}
	l.metrics.JobDuration.WithLabelValues(job.Kind, result).Observe(dur.Seconds())
	l.metrics.JobsProcessed.WithLabelValues(job.Kind, result).Inc()
}

// jobBackoff: 10s, 20s, 40s, 80s, ... tối đa 10 phút.
func jobBackoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	d := 10 * time.Second
	for i := 1; i < attempts; i++ {
		d *= 2
		if d >= 10*time.Minute {
			return 10 * time.Minute
		}
	}
	return d
}
