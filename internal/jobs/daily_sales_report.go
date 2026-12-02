package jobs

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"
)

const DailySalesReportName = "daily_sales_report"

type DailySalesReport struct {
	DB         *sql.DB
	Logger     *slog.Logger
	Timezone   string
	InstanceID string
	ReportDate string
	OutputDir  string
	Trigger    string
	Attempt    int
}

type salesSummary struct {
	ReportDate      string
	StoreID         string
	StoreCode       string
	StoreName       string
	CompletedCount  int64
	CompletedAmount string
	RefundedCount   int64
	RefundedAmount  string
	NetAmount       string
}

func (j *DailySalesReport) Name() string {
	return DailySalesReportName
}

func (j *DailySalesReport) Run(ctx context.Context) error {
	if j.DB == nil {
		return fmt.Errorf("database belum diinisialisasi")
	}

	if j.Logger == nil {
		return fmt.Errorf("logger belum diinisialisasi")
	}

	if j.InstanceID == "" {
		return fmt.Errorf("instance ID wajib diisi")
	}

	if j.OutputDir == "" {
		return fmt.Errorf("REPORT_OUTPUT_DIR wajib diisi")
	}

	if j.Trigger == "" {
		j.Trigger = "manual"
	}

	if j.Attempt <= 0 {
		j.Attempt = 1
	}

	reportDate, err := time.Parse("2006-01-02", j.ReportDate)
	if err != nil {
		return fmt.Errorf("report_date harus menggunakan format YYYY-MM-DD: %w", err)
	}

	location, err := time.LoadLocation(j.Timezone)
	if err != nil {
		return fmt.Errorf("timezone tidak valid: %w", err)
	}

	localStart := time.Date(
		reportDate.Year(),
		reportDate.Month(),
		reportDate.Day(),
		0, 0, 0, 0,
		location,
	)
	localEnd := localStart.AddDate(0, 0, 1)

	startUTC := localStart.UTC()
	endUTC := localEnd.UTC()

	runID, err := newUUID()
	if err != nil {
		return fmt.Errorf("gagal membuat run ID: %w", err)
	}

	startedAt := time.Now().UTC()

	params, err := json.Marshal(map[string]string{
		"report_date": j.ReportDate,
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
		startedAt,
		startedAt,
	)
	if err != nil {
		return fmt.Errorf("gagal mencatat job_runs: %w", err)
	}

	j.Logger.Info(
		"Daily sales report dimulai",
		"event", "job.started",
		"job_name", j.Name(),
		"run_id", runID,
		"report_date", j.ReportDate,
		"trigger", j.Trigger,
		"attempt", j.Attempt,
	)

	rowsAffected := int64(0)

	fail := func(jobErr error, errorKind string) error {
		finishedAt := time.Now().UTC()
		duration := finishedAt.Sub(startedAt).Milliseconds()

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
			rowsAffected,
			errorKind,
			jobErr.Error(),
			finishedAt,
			duration,
		)

		j.Logger.Error(
			"Daily sales report gagal",
			"event", "job.failed",
			"job_name", j.Name(),
			"run_id", runID,
			"report_date", j.ReportDate,
			"error_kind", errorKind,
			"error_message", jobErr.Error(),
		)

		if updateErr != nil {
			return fmt.Errorf("%w; gagal memperbarui job_runs: %v", jobErr, updateErr)
		}

		return jobErr
	}

	summaries, err := j.calculateSummaries(
		ctx,
		j.ReportDate,
		startUTC,
		endUTC,
	)
	if err != nil {
		return fail(err, "database")
	}

	if err := ctx.Err(); err != nil {
		return fail(err, "context")
	}

	if err := j.saveSummaries(ctx, runID, summaries); err != nil {
		return fail(err, "database")
	}

	rowsAffected = int64(len(summaries))

	if err := ctx.Err(); err != nil {
		return fail(err, "context")
	}

	outputPath := filepath.Join(
		j.OutputDir,
		"daily-sales",
		"daily-sales-"+j.ReportDate+".csv",
	)

	if err := writeDailySalesCSV(outputPath, summaries); err != nil {
		return fail(err, "io")
	}

	j.Logger.Info(
		"File daily sales report berhasil ditulis",
		"event", "file.written",
		"job_name", j.Name(),
		"run_id", runID,
		"report_date", j.ReportDate,
		"file_path", outputPath,
	)

	finishedAt := time.Now().UTC()
	duration := finishedAt.Sub(startedAt).Milliseconds()

	_, err = j.DB.ExecContext(
		ctx,
		`
		UPDATE job_runs
		SET status = 'success',
			rows_affected = $2,
			error_kind = NULL,
			error_message = NULL,
			finished_at = $3,
			duration_ms = $4
		WHERE id = $1
		`,
		runID,
		rowsAffected,
		finishedAt,
		duration,
	)
	if err != nil {
		return fail(err, "database")
	}

	j.Logger.Info(
		"Daily sales report selesai",
		"event", "job.finished",
		"job_name", j.Name(),
		"run_id", runID,
		"report_date", j.ReportDate,
		"rows_affected", rowsAffected,
		"duration_ms", duration,
	)

	return nil
}

func (j *DailySalesReport) calculateSummaries(
	ctx context.Context,
	reportDate string,
	startUTC time.Time,
	endUTC time.Time,
) ([]salesSummary, error) {
	rows, err := j.DB.QueryContext(
		ctx,
		`
		SELECT
			$1::date AS report_date,
			s.id AS store_id,
			s.code AS store_code,
			s.name AS store_name,

			COUNT(t.id) FILTER (
				WHERE t.status = 'completed'
			) AS completed_count,

			COALESCE(
				SUM(t.amount) FILTER (
					WHERE t.status = 'completed'
				),
				0
			)::text AS completed_amount,

			COUNT(t.id) FILTER (
				WHERE t.status = 'refunded'
			) AS refunded_count,

			COALESCE(
				SUM(t.amount) FILTER (
					WHERE t.status = 'refunded'
				),
				0
			)::text AS refunded_amount,

			(
				COALESCE(
					SUM(t.amount) FILTER (
						WHERE t.status = 'completed'
					),
					0
				)
				-
				COALESCE(
					SUM(t.amount) FILTER (
						WHERE t.status = 'refunded'
					),
					0
				)
			)::text AS net_amount

		FROM stores s
		LEFT JOIN sales_transactions t
			ON t.store_id = s.id
			AND t.transacted_at >= $2
			AND t.transacted_at < $3

		GROUP BY s.id, s.code, s.name
		ORDER BY s.code ASC
		`,
		reportDate,
		startUTC,
		endUTC,
	)
	if err != nil {
		return nil, fmt.Errorf("gagal menghitung ringkasan transaksi: %w", err)
	}
	defer rows.Close()

	summaries := make([]salesSummary, 0)

	for rows.Next() {
		var summary salesSummary

		err := rows.Scan(
			&summary.ReportDate,
			&summary.StoreID,
			&summary.StoreCode,
			&summary.StoreName,
			&summary.CompletedCount,
			&summary.CompletedAmount,
			&summary.RefundedCount,
			&summary.RefundedAmount,
			&summary.NetAmount,
		)
		if err != nil {
			return nil, fmt.Errorf("gagal membaca ringkasan transaksi: %w", err)
		}

		summaries = append(summaries, summary)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("gagal menyelesaikan pembacaan ringkasan: %w", err)
	}

	return summaries, nil
}

func (j *DailySalesReport) saveSummaries(
	ctx context.Context,
	runID string,
	summaries []salesSummary,
) error {
	tx, err := j.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("gagal memulai transaksi ringkasan: %w", err)
	}
	defer tx.Rollback()

	for _, summary := range summaries {
		id, err := newUUID()
		if err != nil {
			return fmt.Errorf("gagal membuat ID ringkasan: %w", err)
		}

		_, err = tx.ExecContext(
			ctx,
			`
			INSERT INTO daily_sales_summaries (
				id,
				report_date,
				store_id,
				completed_count,
				completed_amount,
				refunded_count,
				refunded_amount,
				net_amount,
				generated_by_run_id,
				generated_at
			)
			VALUES (
				$1, $2, $3, $4, $5, $6, $7, $8, $9, NOW()
			)
			ON CONFLICT (report_date, store_id)
			DO UPDATE SET
				completed_count = EXCLUDED.completed_count,
				completed_amount = EXCLUDED.completed_amount,
				refunded_count = EXCLUDED.refunded_count,
				refunded_amount = EXCLUDED.refunded_amount,
				net_amount = EXCLUDED.net_amount,
				generated_by_run_id = EXCLUDED.generated_by_run_id,
				generated_at = NOW()
			`,
			id,
			summary.ReportDate,
			summary.StoreID,
			summary.CompletedCount,
			summary.CompletedAmount,
			summary.RefundedCount,
			summary.RefundedAmount,
			summary.NetAmount,
			runID,
		)
		if err != nil {
			return fmt.Errorf("gagal menyimpan ringkasan toko %s: %w", summary.StoreCode, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("gagal menyimpan transaksi ringkasan: %w", err)
	}

	return nil
}

func newUUID() (string, error) {
	var value [16]byte

	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}

	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80

	encoded := hex.EncodeToString(value[:])

	return fmt.Sprintf(
		"%s-%s-%s-%s-%s",
		encoded[0:8],
		encoded[8:12],
		encoded[12:16],
		encoded[16:20],
		encoded[20:32],
	), nil
}
