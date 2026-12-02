CREATE TABLE sales_transactions_archive (
    id UUID PRIMARY KEY,
    store_id UUID NOT NULL REFERENCES stores(id),
    invoice_no VARCHAR(50) NOT NULL UNIQUE,
    amount NUMERIC(15,2) NOT NULL CHECK (amount > 0),
    status VARCHAR(20) NOT NULL CHECK (
        status IN ('completed', 'refunded', 'voided')
    ),
    transacted_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    archived_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    archived_by_run_id UUID NOT NULL REFERENCES job_runs(id)
);

