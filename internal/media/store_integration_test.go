package media

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"kyuc/internal/contracts"
	"kyuc/internal/platform/db"
	"kyuc/internal/platform/ids"
	"kyuc/internal/platform/migrate"
)

func testLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func newQueueTestStore(t *testing.T) *Store {
	t.Helper()
	base := os.Getenv("KYUC_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("KYUC_TEST_DATABASE_URL is not set; skipping integration test")
	}
	schema := "test_media_" + strings.ToLower(ids.New("")[:8])
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := migrate.Up(ctx, base, schema, "media-test", Migrations(), nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := db.Open(ctx, base, schema, 3)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		cleanupCtx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer ccancel()
		admin, err := pgxpool.New(cleanupCtx, base)
		if err == nil {
			_, _ = admin.Exec(cleanupCtx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
			admin.Close()
		}
	})
	reg := prometheus.NewRegistry()
	metrics := NewMetrics(reg)
	return NewStore(pool, metrics, db.NewHealth("media-test", pool, db.NewMetrics(reg), testLogger()), testLogger())
}

func testEvent(t *testing.T, eventID string) contracts.OutboxEvent {
	t.Helper()
	payload, err := json.Marshal(contracts.AssetUploadedEvent{
		AssetID: "ast_1234567890abcdef", SHA256: strings.Repeat("ab", 32), Mime: "image/jpeg", SizeBytes: 123,
		Provider: "b2", Bucket: "b", ObjectKey: "originals/x.jpg",
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return contracts.OutboxEvent{ID: eventID, Topic: contracts.TopicAssetUploaded, AggregateID: "ast_1234567890abcdef", Payload: payload}
}

func TestQueueEnqueueClaimRetryDead(t *testing.T) {
	store := newQueueTestStore(t)
	ctx := context.Background()

	created, ignored, err := store.EnqueueEvent(ctx, testEvent(t, "evt_1234567890abcdef"))
	if err != nil || !created || ignored {
		t.Fatalf("EnqueueEvent: created=%v ignored=%v err=%v", created, ignored, err)
	}
	created, _, err = store.EnqueueEvent(ctx, testEvent(t, "evt_1234567890abcdef"))
	if err != nil || created {
		t.Fatalf("duplicate EnqueueEvent: created=%v err=%v, want created=false", created, err)
	}
	_, ignored, err = store.EnqueueEvent(ctx, contracts.OutboxEvent{ID: "evt_other", Topic: "memory.created", Payload: []byte(`{}`)})
	if err != nil || !ignored {
		t.Fatalf("unknown topic: ignored=%v err=%v", ignored, err)
	}
	if _, _, err := store.EnqueueEvent(ctx, contracts.OutboxEvent{ID: "evt_bad", Topic: contracts.TopicAssetUploaded, Payload: []byte(`{}`)}); err != ErrBadPayload {
		t.Fatalf("bad payload err = %v, want ErrBadPayload", err)
	}

	job, ok, err := store.ClaimJob(ctx, "worker-test")
	if err != nil || !ok {
		t.Fatalf("ClaimJob: ok=%v err=%v", ok, err)
	}
	if job.Status != "running" || job.Attempts != 1 || job.Kind != JobKindVerifyAsset {
		t.Fatalf("unexpected job: %+v", job)
	}
	if _, ok, _ := store.ClaimJob(ctx, "worker-test"); ok {
		t.Fatal("no second job should be claimable")
	}

	attemptID, err := store.StartAttempt(ctx, job.ID, job.Attempts, time.Now())
	if err != nil || attemptID == 0 {
		t.Fatalf("StartAttempt: id=%d err=%v", attemptID, err)
	}
	if err := store.FinishAttempt(ctx, attemptID, "boom"); err != nil {
		t.Fatalf("FinishAttempt: %v", err)
	}
	if err := store.RetryJob(ctx, job.ID, time.Now().Add(-time.Second), "boom"); err != nil {
		t.Fatalf("RetryJob: %v", err)
	}
	job2, ok, err := store.ClaimJob(ctx, "worker-test")
	if err != nil || !ok || job2.Attempts != 2 {
		t.Fatalf("second ClaimJob: ok=%v attempts=%d err=%v", ok, job2.Attempts, err)
	}
	if err := store.CompleteJob(ctx, job2.ID); err != nil {
		t.Fatalf("CompleteJob: %v", err)
	}
	store.RefreshCounts(ctx)
	counts, err := store.q.JobCountsByStatus(ctx)
	if err != nil {
		t.Fatalf("JobCountsByStatus: %v", err)
	}
	if len(counts) != 1 || counts[0].Status != "done" || counts[0].Count != 1 {
		t.Fatalf("unexpected counts: %+v", counts)
	}
	if next, err := store.NextRunAt(ctx); err != nil || next != nil {
		t.Fatalf("NextRunAt = %v, %v; want nil", next, err)
	}

	// Job thứ hai đi tới dead-letter.
	if _, _, err := store.EnqueueEvent(ctx, testEvent(t, "evt_2234567890abcdef")); err != nil {
		t.Fatalf("enqueue second: %v", err)
	}
	deadJob, ok, err := store.ClaimJob(ctx, "worker-test")
	if err != nil || !ok {
		t.Fatalf("claim dead job: %v %v", ok, err)
	}
	if err := store.DeadJob(ctx, deadJob.ID, "permanent failure"); err != nil {
		t.Fatalf("DeadJob: %v", err)
	}
	if _, ok, err := store.ClaimJob(ctx, "worker-test"); err != nil || ok {
		t.Fatalf("dead job must not be claimable: ok=%v err=%v", ok, err)
	}
}

func TestRequeueStaleJobs(t *testing.T) {
	store := newQueueTestStore(t)
	ctx := context.Background()
	if _, _, err := store.EnqueueEvent(ctx, testEvent(t, "evt_3234567890abcdef")); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	job, ok, err := store.ClaimJob(ctx, "crashed-worker")
	if err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE jobs SET locked_at = now() - interval '10 minutes' WHERE id = $1`, job.ID); err != nil {
		t.Fatalf("age job: %v", err)
	}
	n, err := store.RequeueStale(ctx)
	if err != nil || n != 1 {
		t.Fatalf("RequeueStale = %d, %v; want 1", n, err)
	}
	reclaimed, ok, err := store.ClaimJob(ctx, "new-worker")
	if err != nil || !ok || reclaimed.ID != job.ID {
		t.Fatalf("reclaim: ok=%v id=%v err=%v", ok, reclaimed.ID, err)
	}
	if reclaimed.Attempts != 2 {
		t.Fatalf("attempts = %d, want 2", reclaimed.Attempts)
	}
}
