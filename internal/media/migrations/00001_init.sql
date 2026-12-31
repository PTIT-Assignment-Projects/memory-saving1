-- +goose Up
-- Media worker sở hữu hàng đợi job và lịch sử từng lần chạy.
CREATE TABLE jobs (
    id text PRIMARY KEY,
    event_id text NOT NULL UNIQUE,
    kind text NOT NULL,
    payload jsonb NOT NULL,
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'done', 'dead')),
    attempts integer NOT NULL DEFAULT 0,
    max_attempts integer NOT NULL DEFAULT 5,
    run_at timestamptz NOT NULL DEFAULT now(),
    locked_at timestamptz,
    locked_by text,
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX jobs_claim_idx ON jobs (run_at) WHERE status = 'queued';
CREATE INDEX jobs_status_idx ON jobs (status);

CREATE TABLE job_attempts (
    id bigserial PRIMARY KEY,
    job_id text NOT NULL REFERENCES jobs (id) ON DELETE CASCADE,
    attempt integer NOT NULL,
    started_at timestamptz NOT NULL,
    finished_at timestamptz,
    error text
);

CREATE INDEX job_attempts_job_idx ON job_attempts (job_id);

-- +goose Down
DROP TABLE job_attempts;
DROP TABLE jobs;
