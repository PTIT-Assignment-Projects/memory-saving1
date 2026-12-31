-- name: InsertJob :one
INSERT INTO jobs (id, event_id, kind, payload, max_attempts)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (event_id) DO UPDATE SET updated_at = jobs.updated_at
RETURNING *;

-- name: ClaimJob :one
WITH next AS (
    SELECT id FROM jobs
    WHERE status = 'queued' AND run_at <= now()
    ORDER BY run_at
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
UPDATE jobs j
SET status = 'running',
    locked_at = now(),
    locked_by = $1,
    attempts = j.attempts + 1,
    updated_at = now()
FROM next
WHERE j.id = next.id
RETURNING j.*;

-- name: CompleteJob :exec
UPDATE jobs
SET status = 'done', locked_at = NULL, locked_by = NULL, last_error = NULL, updated_at = now()
WHERE id = $1;

-- name: RetryJob :exec
UPDATE jobs
SET status = 'queued', run_at = $2, locked_at = NULL, locked_by = NULL, last_error = $3, updated_at = now()
WHERE id = $1;

-- name: DeadJob :exec
UPDATE jobs
SET status = 'dead', locked_at = NULL, locked_by = NULL, last_error = $2, updated_at = now()
WHERE id = $1;

-- name: RequeueStaleJobs :execrows
UPDATE jobs
SET status = 'queued', locked_at = NULL, locked_by = NULL, run_at = now(), updated_at = now()
WHERE status = 'running' AND locked_at < now() - interval '5 minutes';

-- name: InsertJobAttempt :one
INSERT INTO job_attempts (job_id, attempt, started_at)
VALUES ($1, $2, $3)
RETURNING id;

-- name: FinishJobAttempt :exec
UPDATE job_attempts SET finished_at = now(), error = $2 WHERE id = $1;

-- name: JobCountsByStatus :many
SELECT status, count(*)::bigint AS count FROM jobs GROUP BY status;

-- name: OldestQueuedSeconds :one
SELECT COALESCE(EXTRACT(EPOCH FROM (now() - MIN(run_at))), 0)::bigint AS oldest_seconds
FROM jobs
WHERE status = 'queued' AND run_at <= now();

-- name: NextQueuedRunAt :one
SELECT MIN(run_at)::timestamptz AS next_run_at FROM jobs WHERE status = 'queued';
