package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const CleanupRetentionName = "cleanup_retention"

var dailySalesFilenamePattern = regexp.MustCompile(
	`^daily-sales-(\d{4}-\d{2}-\d{2})\.csv$`,
)

type CleanupRetention struct {
	DB                      *sql.DB
	Logger                  *slog.Logger
	InstanceID              string
	Timezone                string
	ReportOutputDir         string
	ReportFileRetentionDays int
	JobRunsRetentionDays    int
	DryRun                  bool
	Trigger                 string
	Attempt                 int
	ScheduledAt             time.Time
}

func (j *CleanupRetention) Name() string {
	return CleanupRetentionName
}

func (j *CleanupRetention) Run(ctx context.Context) error {
	if j.DB == nil {
		return fmt.Errorf("database belum diinisialisasi")
	}
	if j.Logger == nil {
		return fmt.Errorf("logger belum diinisialisasi")
	}
	if j.InstanceID == "" {
		return fmt.Errorf("instance ID wajib diisi")
	}
	if j.ReportFileRetentionDays <= 0 {
		return fmt.Errorf("REPORT_FILE_RETENTION_DAYS harus lebih dari 0")
	}
	if j.JobRunsRetentionDays <= 0 {
		return fmt.Errorf("JOB_RUNS_RETENTION_DAYS harus lebih dari 0")
	}
	if j.ReportOutputDir == "" {
		j.ReportOutputDir = "output"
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

	localScheduledAt := j.ScheduledAt.In(location)
	fileCutoffDate := localScheduledAt.
		AddDate(0, 0, -j.ReportFileRetentionDays).
		Format("2006-01-02")

	jobRunsCutoff := j.ScheduledAt.UTC().
		AddDate(0, 0, -j.JobRunsRetentionDays)

	runID, err := newUUID()
	if err != nil {
		return fmt.Errorf("gagal membuat run ID: %w", err)
	}

	startedAt := time.Now().UTC()

	params, err := json.Marshal(map[string]interface{}{
		"report_file_retention_days": j.ReportFileRetentionDays,
		"job_runs_retention_days":    j.JobRunsRetentionDays,
		"file_cutoff_date":           fileCutoffDate,
		"job_runs_cutoff":            jobRunsCutoff.Format(time.RFC3339),
		"dry_run":                    j.DryRun,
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
		"Proses cleanup dimulai",
		"event", "job.started",
		"scheduled_at", j.ScheduledAt.Format(time.RFC3339),
		"file_cutoff_date", fileCutoffDate,
		"job_runs_cutoff", jobRunsCutoff.Format(time.RFC3339),
		"dry_run", j.DryRun,
	)

	var filesDeleted int64
	var jobRunsDeleted int64

	fail := func(jobErr error, errorKind string) error {
		finishedAt := time.Now().UTC()
		duration := finishedAt.Sub(startedAt).Milliseconds()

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
			jobRunsDeleted,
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
			"Proses cleanup gagal",
			"event", "job.failed",
			"duration_ms", duration,
			"rows_affected", jobRunsDeleted,
			"files_deleted", filesDeleted,
			"dry_run", j.DryRun,
			"error_kind", errorKind,
			"error_message", jobErr.Error(),
		)

		return jobErr
	}

	if err := ctx.Err(); err != nil {
		return fail(err, "shutdown")
	}

	filesDeleted, err = j.cleanupReportFiles(
		ctx,
		jobLogger,
		fileCutoffDate,
	)
	if err != nil {
		return fail(err, "io")
	}

	if err := ctx.Err(); err != nil {
		return fail(err, "shutdown")
	}

	jobRunsDeleted, err = j.cleanupJobRuns(
		ctx,
		jobLogger,
		runID,
		jobRunsCutoff,
	)
	if err != nil {
		return fail(err, "database")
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
		jobRunsDeleted,
		finishedAt,
		duration,
	)
	if err != nil {
		return fail(
			fmt.Errorf("gagal memperbarui status job_runs: %w", err),
			"database",
		)
	}

	jobLogger.Info(
		"Proses cleanup selesai",
		"event", "job.finished",
		"duration_ms", duration,
		"rows_affected", jobRunsDeleted,
		"files_deleted", filesDeleted,
		"dry_run", j.DryRun,
	)

	return nil
}

func (j *CleanupRetention) cleanupReportFiles(
	ctx context.Context,
	logger *slog.Logger,
	cutoffDate string,
) (int64, error) {
	outputDir, err := filepath.Abs(j.ReportOutputDir)
	if err != nil {
		return 0, fmt.Errorf("gagal menentukan folder output: %w", err)
	}

	rootInfo, err := os.Lstat(outputDir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("gagal memeriksa folder output: %w", err)
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return 0, fmt.Errorf("folder output bukan direktori biasa")
	}

	dailySalesDir := filepath.Join(outputDir, "daily-sales")

	dirInfo, err := os.Lstat(dailySalesDir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("gagal memeriksa folder daily-sales: %w", err)
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return 0, fmt.Errorf("folder daily-sales bukan direktori biasa")
	}

	entries, err := os.ReadDir(dailySalesDir)
	if err != nil {
		return 0, fmt.Errorf("gagal membaca folder daily-sales: %w", err)
	}

	var filesDeleted int64

	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return filesDeleted, err
		}

		filename := entry.Name()
		match := dailySalesFilenamePattern.FindStringSubmatch(filename)

		if match == nil {
			if entry.IsDir() {
				continue
			}

			logger.Warn(
				"File diabaikan karena nama tidak valid",
				"event", "file.ignored",
				"file_path", filepath.Join(dailySalesDir, filename),
				"reason", "invalid_filename",
			)
			continue
		}

		reportDate, err := time.Parse("2006-01-02", match[1])
		if err != nil || reportDate.Format("2006-01-02") != match[1] {
			logger.Warn(
				"File diabaikan karena tanggal tidak valid",
				"event", "file.ignored",
				"file_path", filepath.Join(dailySalesDir, filename),
				"reason", "invalid_date",
			)
			continue
		}

		if match[1] >= cutoffDate {
			continue
		}

		filePath := filepath.Join(dailySalesDir, filename)

		fileInfo, err := os.Lstat(filePath)
		if err != nil {
			return filesDeleted, fmt.Errorf(
				"gagal memeriksa file %s: %w",
				filename,
				err,
			)
		}

		if fileInfo.Mode()&os.ModeSymlink != 0 || !fileInfo.Mode().IsRegular() {
			logger.Warn(
				"File diabaikan karena bukan file biasa",
				"event", "file.ignored",
				"file_path", filePath,
				"reason", "not_regular_file",
			)
			continue
		}

		if !j.DryRun {
			if err := os.Remove(filePath); err != nil {
				return filesDeleted, fmt.Errorf(
					"gagal menghapus file %s: %w",
					filename,
					err,
				)
			}
		}

		filesDeleted++

		logger.Info(
			"File laporan memenuhi aturan cleanup",
			"event", "file.deleted",
			"file_path", filePath,
			"dry_run", j.DryRun,
		)
	}

	return filesDeleted, nil
}

func (j *CleanupRetention) cleanupJobRuns(
	ctx context.Context,
	logger *slog.Logger,
	currentRunID string,
	cutoff time.Time,
) (int64, error) {
	const candidateQuery = `
		SELECT COUNT(*)
		FROM job_runs AS jr
		WHERE jr.started_at < $1
			AND jr.status <> 'running'
			AND jr.id <> $2
			AND NOT EXISTS (
				SELECT 1
				FROM daily_sales_summaries AS d
				WHERE d.generated_by_run_id = jr.id
			)
			AND NOT EXISTS (
				SELECT 1
				FROM sales_transactions_archive AS a
				WHERE a.archived_by_run_id = jr.id
			)
	`

	if j.DryRun {
		var candidates int64

		err := j.DB.QueryRowContext(
			ctx,
			candidateQuery,
			cutoff,
			currentRunID,
		).Scan(&candidates)
		if err != nil {
			return 0, fmt.Errorf("gagal menghitung job_runs kandidat: %w", err)
		}

		logger.Info(
			"Simulasi cleanup job_runs selesai",
			"event", "job_runs.cleanup_preview",
			"candidates", candidates,
			"dry_run", true,
		)

		return 0, nil
	}

	result, err := j.DB.ExecContext(
		ctx,
		`
		DELETE FROM job_runs AS jr
		WHERE jr.started_at < $1
			AND jr.status <> 'running'
			AND jr.id <> $2
			AND NOT EXISTS (
				SELECT 1
				FROM daily_sales_summaries AS d
				WHERE d.generated_by_run_id = jr.id
			)
			AND NOT EXISTS (
				SELECT 1
				FROM sales_transactions_archive AS a
				WHERE a.archived_by_run_id = jr.id
			)
		`,
		cutoff,
		currentRunID,
	)
	if err != nil {
		return 0, fmt.Errorf("gagal menghapus job_runs lama: %w", err)
	}

	deleted, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("gagal membaca jumlah job_runs terhapus: %w", err)
	}

	logger.Info(
		"Riwayat job_runs lama dibersihkan",
		"event", "job_runs.cleaned",
		"rows_affected", deleted,
		"dry_run", false,
	)

	return deleted, nil
}
