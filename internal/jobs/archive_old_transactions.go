package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"
)

const ArchiveOldTransactionsName = "archive_old_transactions"

type ArchiveOldTransactions struct {
	DB            *sql.DB
	Logger        *slog.Logger
	InstanceID    string
	Timezone      string
	RetentionDays int
	BatchSize     int
	Trigger       string
	Attempt       int
	ScheduledAt   time.Time
}

func (j *ArchiveOldTransactions) Name() string {
	return ArchiveOldTransactionsName
}

func (j *ArchiveOldTransactions) Run(ctx context.Context) error {
	if j.DB == nil {
		return fmt.Errorf("database belum diinisialisasi")
	}
	if j.Logger == nil {
		return fmt.Errorf("logger belum diinisialisasi")
	}
	if j.InstanceID == "" {
		return fmt.Errorf("instance ID wajib diisi")
	}
	if j.RetentionDays <= 0 {
		return fmt.Errorf("ARCHIVE_RETENTION_DAYS harus lebih dari 0")
	}
	if j.BatchSize < 100 || j.BatchSize > 10000 {
		return fmt.Errorf("ARCHIVE_BATCH_SIZE harus antara 100 dan 10000")
	}
	if j.Timezone == "" {
		j.Timezone = "Asia/Jakarta"
	}
	if j.Trigger == "" {
		j.Trigger = "manual"
	}
	if j.Attempt <= 0 {
		j.Attempt = 1
	}
	if j.ScheduledAt.IsZero() {
		j.ScheduledAt = time.Now().UTC()
	}

	location, err := time.LoadLocation(j.Timezone)
	if err != nil {
		return fmt.Errorf("timezone tidak valid: %w", err)
	}

	// Cutoff dihitung dari pukul 00.00 pada tanggal lokal
	// scheduled_at, dikurangi masa retensi.
	localScheduledAt := j.ScheduledAt.In(location)
	cutoffLocal := time.Date(
		localScheduledAt.Year(),
		localScheduledAt.Month(),
		localScheduledAt.Day(),
		0, 0, 0, 0,
		location,
	).AddDate(0, 0, -j.RetentionDays)

	cutoffAt := cutoffLocal.UTC()

	runID, err := newUUID()
	if err != nil {
		return fmt.Errorf("gagal membuat run ID: %w", err)
	}

	startedAt := time.Now().UTC()

	params, err := json.Marshal(map[string]interface{}{
		"cutoff_at":  cutoffAt.Format(time.RFC3339),
		"batch_size": j.BatchSize,
	})
	if err != nil {
		return fmt.Errorf("gagal membuat parameter job: %w", err)
	}

	_, err = j.DB.ExecContext(
		ctx,
		`
		INSERT INTO job_runs (
			id,
			job_name,
			trigger,
			attempt,
			status,
			instance_id,
			params,
			rows_affected,
			scheduled_at,
			started_at
		)
		VALUES ($1, $2, $3, $4, 'running', $5, $6, 0, $7, $8)
		`,
		runID,
		j.Name(),
		j.Trigger,
		j.Attempt,
		j.InstanceID,
		params,
		j.ScheduledAt,
		startedAt,
	)
	if err != nil {
		return fmt.Errorf("gagal mencatat job_runs: %w", err)
	}

	jobLogger := j.Logger.With(
		"job_name", j.Name(),
		"run_id", runID,
		"trigger", j.Trigger,
		"attempt", j.Attempt,
	)

	jobLogger.Info(
		"Proses archive dimulai",
		"event", "job.started",
		"scheduled_at", j.ScheduledAt.Format(time.RFC3339),
		"cutoff_at", cutoffAt.Format(time.RFC3339),
	)

	var totalArchived int64
	var batchNo int

	fail := func(jobErr error) error {
		finishedAt := time.Now().UTC()
		duration := finishedAt.Sub(startedAt).Milliseconds()

		errorKind := "database"
		if ctx.Err() == context.DeadlineExceeded {
			errorKind = "timeout"
		} else if ctx.Err() == context.Canceled {
			errorKind = "shutdown"
		}

		_, updateErr := j.DB.ExecContext(
			context.Background(),
			`
			UPDATE job_runs
			SET status = 'failed',
				rows_affected = $2,
				error_kind = $3,
				error_message = $4,
				finished_at = $5,
				duration_ms = $6
			WHERE id = $1
			`,
			runID,
			totalArchived,
			errorKind,
			jobErr.Error(),
			finishedAt,
			duration,
		)
		if updateErr != nil {
			jobLogger.Error(
				"Gagal memperbarui status job_runs",
				"event", "job.run_update_failed",
				"error_message", updateErr.Error(),
			)
		}

		jobLogger.Error(
			"Proses archive gagal",
			"event", "job.failed",
			"duration_ms", duration,
			"rows_affected", totalArchived,
			"error_kind", errorKind,
			"error_message", jobErr.Error(),
		)

		return jobErr
	}

	for {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}

		tx, err := j.DB.BeginTx(ctx, nil)
		if err != nil {
			return fail(fmt.Errorf("gagal memulai transaksi batch: %w", err))
		}

		var selectedCount int64
		var copiedCount int64
		var deletedCount int64

		err = tx.QueryRowContext(
			ctx,
			`
			WITH batch AS MATERIALIZED (
				SELECT
					id,
					store_id,
					invoice_no,
					amount,
					status,
					transacted_at,
					created_at
				FROM sales_transactions
				WHERE transacted_at < $1
				ORDER BY transacted_at ASC, id ASC
				LIMIT $2
				FOR UPDATE
			),
			inserted AS (
				INSERT INTO sales_transactions_archive (
					id,
					store_id,
					invoice_no,
					amount,
					status,
					transacted_at,
					created_at,
					archived_at,
					archived_by_run_id
				)
				SELECT
					id,
					store_id,
					invoice_no,
					amount,
					status,
					transacted_at,
					created_at,
					NOW(),
					$3
				FROM batch
				RETURNING id
			),
			deleted AS (
				DELETE FROM sales_transactions AS source
				USING inserted
				WHERE source.id = inserted.id
				RETURNING source.id
			)
			SELECT
				(SELECT COUNT(*) FROM batch),
				(SELECT COUNT(*) FROM inserted),
				(SELECT COUNT(*) FROM deleted)
			`,
			cutoffAt,
			j.BatchSize,
			runID,
		).Scan(
			&selectedCount,
			&copiedCount,
			&deletedCount,
		)

		if err != nil {
			_ = tx.Rollback()
			return fail(fmt.Errorf("gagal memindahkan transaksi: %w", err))
		}

		if selectedCount != copiedCount || copiedCount != deletedCount {
			_ = tx.Rollback()
			return fail(fmt.Errorf(
				"jumlah transaksi tidak cocok: dipilih=%d disalin=%d dihapus=%d",
				selectedCount,
				copiedCount,
				deletedCount,
			))
		}

		if err := tx.Commit(); err != nil {
			return fail(fmt.Errorf("gagal commit batch: %w", err))
		}

		if selectedCount == 0 {
			break
		}

		batchNo++
		totalArchived += deletedCount

		jobLogger.Info(
			"Batch archive berhasil diproses",
			"event", "batch.processed",
			"batch_no", batchNo,
			"batch_size", selectedCount,
			"rows_affected", deletedCount,
		)
	}

	finishedAt := time.Now().UTC()
	duration := finishedAt.Sub(startedAt).Milliseconds()

	_, err = j.DB.ExecContext(
		ctx,
		`
		UPDATE job_runs
		SET status = 'success',
			rows_affected = $2,
			finished_at = $3,
			duration_ms = $4
		WHERE id = $1
		`,
		runID,
		totalArchived,
		finishedAt,
		duration,
	)
	if err != nil {
		return fail(fmt.Errorf("gagal menyimpan hasil job: %w", err))
	}

	jobLogger.Info(
		"Proses archive selesai",
		"event", "job.finished",
		"duration_ms", duration,
		"rows_affected", totalArchived,
	)

	return nil
}
