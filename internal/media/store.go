package media

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"kyuc/internal/contracts"
	"kyuc/internal/media/db"
	"kyuc/internal/platform/db"
	"kyuc/internal/platform/ids"
)

var ErrBadPayload = errors.New("media: invalid event payload")

const JobKindVerifyAsset = "verify_asset"

type Store struct {
	pool    *pgxpool.Pool
	q       *mediadb.Queries
	health  *db.Health
	metrics *Metrics
	log     *slog.Logger
}

func NewStore(pool *pgxpool.Pool, metrics *Metrics, health *db.Health, log *slog.Logger) *Store {
	return &Store{pool: pool, q: mediadb.New(pool), health: health, metrics: metrics, log: log}
}

func (s *Store) Observe(err error) {
	if s.health != nil {
		s.health.Observe(err)
	}
}

// EnqueueEvent biến outbox event thành job idempotent theo event_id.
// Trả về created=false nếu event đã được xử lý trước đó hoặc topic không hỗ trợ.
func (s *Store) EnqueueEvent(ctx context.Context, ev contracts.OutboxEvent) (created bool, ignored bool, err error) {
	if ev.Topic != contracts.TopicAssetUploaded {
		return false, true, nil
	}
	var payload contracts.AssetUploadedEvent
	if err := json.Unmarshal(ev.Payload, &payload); err != nil {
		return false, false, ErrBadPayload
	}
	if payload.AssetID == "" || payload.SHA256 == "" || payload.Provider == "" || payload.ObjectKey == "" {
		return false, false, ErrBadPayload
	}
	jobID := ids.New("job")
	job, err := s.q.InsertJob(ctx, mediadb.InsertJobParams{
		ID:          jobID,
		EventID:     ev.ID,
		Kind:        JobKindVerifyAsset,
		Payload:     ev.Payload,
		MaxAttempts: 5,
	})
	if err != nil {
		return false, false, err
	}
	return job.ID == jobID, false, nil
}

func (s *Store) ClaimJob(ctx context.Context, workerID string) (mediadb.Job, bool, error) {
	job, err := s.q.ClaimJob(ctx, pgtype.Text{String: workerID, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		return mediadb.Job{}, false, nil
	}
	if err != nil {
		return mediadb.Job{}, false, err
	}
	return job, true, nil
}

func (s *Store) RequeueStale(ctx context.Context) (int64, error) {
	return s.q.RequeueStaleJobs(ctx)
}

func (s *Store) StartAttempt(ctx context.Context, jobID string, attempt int32, startedAt time.Time) (int64, error) {
	return s.q.InsertJobAttempt(ctx, mediadb.InsertJobAttemptParams{
		JobID: jobID, Attempt: attempt, StartedAt: pgtype.Timestamptz{Time: startedAt, Valid: true},
	})
}

func (s *Store) FinishAttempt(ctx context.Context, attemptID int64, errMsg string) error {
	var e pgtype.Text
	if errMsg != "" {
		e = pgtype.Text{String: truncate(errMsg, 1000), Valid: true}
	}
	return s.q.FinishJobAttempt(ctx, mediadb.FinishJobAttemptParams{ID: attemptID, Error: e})
}

func (s *Store) CompleteJob(ctx context.Context, id string) error {
	return s.q.CompleteJob(ctx, id)
}

func (s *Store) RetryJob(ctx context.Context, id string, runAt time.Time, errMsg string) error {
	return s.q.RetryJob(ctx, mediadb.RetryJobParams{
		ID: id, RunAt: pgtype.Timestamptz{Time: runAt, Valid: true}, LastError: pgtype.Text{String: truncate(errMsg, 1000), Valid: true},
	})
}

func (s *Store) DeadJob(ctx context.Context, id, errMsg string) error {
	return s.q.DeadJob(ctx, mediadb.DeadJobParams{ID: id, LastError: pgtype.Text{String: truncate(errMsg, 1000), Valid: true}})
}

func (s *Store) RefreshCounts(ctx context.Context) {
	rows, err := s.q.JobCountsByStatus(ctx)
	if err != nil {
		s.Observe(err)
		s.log.Warn("refresh job counts failed", "error", err.Error())
		return
	}
	seen := map[string]bool{}
	for _, row := range rows {
		seen[row.Status] = true
		s.metrics.Jobs.WithLabelValues(row.Status).Set(float64(row.Count))
	}
	for _, st := range []string{"queued", "running", "done", "dead"} {
		if !seen[st] {
			s.metrics.Jobs.WithLabelValues(st).Set(0)
		}
	}
	oldest, err := s.q.OldestQueuedSeconds(ctx)
	if err == nil {
		s.metrics.OldestQueued.Set(float64(oldest))
	}
}

func (s *Store) NextRunAt(ctx context.Context) (*time.Time, error) {
	row, err := s.q.NextQueuedRunAt(ctx)
	if err != nil {
		return nil, err
	}
	if !row.Valid {
		return nil, nil
	}
	t := row.Time
	return &t, nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
