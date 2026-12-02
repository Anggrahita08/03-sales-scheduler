CREATE TABLE job_runs (
    id UUID PRIMARY KEY,
    job_name VARCHAR(50) NOT NULL,
    trigger VARCHAR(20) NOT NULL CHECK (
        trigger IN ('schedule', 'catchup', 'retry', 'manual')
    ),
    attempt INTEGER NOT NULL CHECK (attempt >= 1),
    status VARCHAR(20) NOT NULL CHECK (
        status IN ('running', 'success', 'failed', 'skipped')
    ),
    instance_id VARCHAR(100) NOT NULL,
    params JSONB,
    rows_affected BIGINT NOT NULL DEFAULT 0,
    error_kind VARCHAR(30),
    error_message TEXT,
    scheduled_at TIMESTAMPTZ NOT NULL,
    started_at TIMESTAMPTZ NOT NULL,
    finished_at TIMESTAMPTZ,
    duration_ms INTEGER
);