CREATE TABLE daily_sales_summaries (
    id UUID PRIMARY KEY,
    report_date DATE NOT NULL,
    store_id UUID NOT NULL REFERENCES stores(id),
    completed_count INTEGER NOT NULL DEFAULT 0,
    completed_amount NUMERIC(15,2) NOT NULL DEFAULT 0,
    refunded_count INTEGER NOT NULL DEFAULT 0,
    refunded_amount NUMERIC(15,2) NOT NULL DEFAULT 0,
    net_amount NUMERIC(15,2) NOT NULL DEFAULT 0,
    generated_by_run_id UUID NOT NULL REFERENCES job_runs(id),
    generated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT unique_daily_summary
        UNIQUE (report_date, store_id)
);
