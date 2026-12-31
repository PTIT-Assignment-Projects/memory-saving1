-- +goose Up
-- Search-backup sở hữu lịch sử backup, kiểm tra khôi phục và ảnh chụp hạn mức storage.
CREATE TABLE backup_runs (
    id text PRIMARY KEY,
    started_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    status text NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'success', 'failed')),
    provider text,
    bucket text,
    object_key text,
    size_bytes bigint,
    sha256 char(64),
    error text,
    restore_verified_at timestamptz
);

CREATE INDEX backup_runs_started_idx ON backup_runs (started_at DESC);

CREATE TABLE quota_snapshots (
    id bigserial PRIMARY KEY,
    provider text NOT NULL,
    used_bytes bigint NOT NULL,
    quota_bytes bigint NOT NULL,
    captured_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX quota_snapshots_provider_idx ON quota_snapshots (provider, captured_at DESC);

-- +goose Down
DROP TABLE quota_snapshots;
DROP TABLE backup_runs;
