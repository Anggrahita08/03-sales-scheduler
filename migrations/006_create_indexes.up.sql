CREATE INDEX idx_sales_transactions_transacted_at
ON sales_transactions (transacted_at);

CREATE INDEX idx_sales_transactions_store_transacted_at
ON sales_transactions (store_id, transacted_at);

CREATE INDEX idx_job_runs_job_name_started_at
ON job_runs (job_name, started_at);
