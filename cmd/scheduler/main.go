package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"sales-scheduler/internal/config"
	"sales-scheduler/internal/database"
	"sales-scheduler/internal/jobs"
	"sales-scheduler/internal/logging"
	"sales-scheduler/internal/seed"

	_ "time/tzdata"
)

func main() {
	cfg, err := config.LoadConfig()
	if err != nil {
		logger := newConfigLogger()

		logger.Error(
			"Konfigurasi tidak valid",
			"event", logging.EventConfigInvalid,
			"error_message", err.Error(),
		)

		os.Exit(2)
	}

	logger := logging.NewLogger(cfg.LogLevel).With(
		"service", logging.ServiceName,
		"env", cfg.AppEnv,
		"version", cfg.ServiceVersion,
		"instance_id", cfg.InstanceID,
	)

	if err := execute(cfg, logger); err != nil {
		logger.Error(
			"Aplikasi gagal dijalankan",
			"event", logging.EventApplicationError,
			"error_message", err.Error(),
		)

		os.Exit(1)
	}
}

func newConfigLogger() *slog.Logger {
	hostname, err := os.Hostname()
	if err != nil || strings.TrimSpace(hostname) == "" {
		hostname = "local"
	}

	appEnv := strings.TrimSpace(os.Getenv("APP_ENV"))
	if appEnv == "" {
		appEnv = "local"
	}

	version := strings.TrimSpace(os.Getenv("SERVICE_VERSION"))
	if version == "" {
		version = "dev"
	}

	instanceID := strings.TrimSpace(os.Getenv("INSTANCE_ID"))
	if instanceID == "" {
		instanceID = hostname
	}

	return logging.NewLogger("info").With(
		"service", logging.ServiceName,
		"env", appEnv,
		"version", version,
		"instance_id", instanceID,
	)
}

func execute(cfg config.Config, logger *slog.Logger) error {
	if len(os.Args) < 2 {
		return fmt.Errorf(
			"subcommand wajib diisi, gunakan: scheduler seed atau scheduler run",
		)
	}

	command := os.Args[1]

	switch command {
	case "seed":
		return runSeed(cfg, logger, os.Args[2:])

	case "run":
		return runJob(cfg, logger, os.Args[2:])

	default:
		return fmt.Errorf("subcommand tidak dikenal: %s", command)
	}

}
func runJob(
	cfg config.Config,
	logger *slog.Logger,
	args []string,
) error {
	if len(args) == 0 {
		return fmt.Errorf("nama job wajib diisi")
	}

	jobName := args[0]

	switch jobName {
	case jobs.DailySalesReportName:
		return runDailySalesReport(cfg, logger, args[1:])

	case jobs.ArchiveOldTransactionsName:
		return runArchiveOldTransactions(cfg, logger, args[1:])

	case jobs.CleanupRetentionName:
		return runCleanupRetention(cfg, logger, args[1:])

	default:
		return fmt.Errorf("job tidak dikenal: %s", jobName)
	}
}

func runDailySalesReport(
	cfg config.Config,
	logger *slog.Logger,
	args []string,
) error {
	location, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		return fmt.Errorf("timezone tidak valid: %w", err)
	}

	defaultDate := time.Now().
		In(location).
		AddDate(0, 0, -1).
		Format("2006-01-02")

	jobFlags := flag.NewFlagSet(
		"daily_sales_report",
		flag.ContinueOnError,
	)
	jobFlags.SetOutput(io.Discard)

	reportDate := jobFlags.String(
		"date",
		defaultDate,
		"Tanggal laporan dengan format YYYY-MM-DD",
	)

	if err := jobFlags.Parse(args); err != nil {
		return fmt.Errorf("flag daily_sales_report tidak valid: %w", err)
	}

	if jobFlags.NArg() > 0 {
		return fmt.Errorf("argumen tidak dikenal: %s", jobFlags.Arg(0))
	}

	if _, err := time.Parse("2006-01-02", *reportDate); err != nil {
		return fmt.Errorf("format tanggal harus YYYY-MM-DD: %w", err)
	}

	ctx := context.Background()

	db, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("gagal menghubungkan database: %w", err)
	}
	defer db.Close()

	outputDir := strings.TrimSpace(os.Getenv("REPORT_OUTPUT_DIR"))
	if outputDir == "" {
		outputDir = "output"
	}

	job := &jobs.DailySalesReport{
		DB:         db,
		Logger:     logger,
		Timezone:   cfg.Timezone,
		InstanceID: cfg.InstanceID,
		ReportDate: *reportDate,
		OutputDir:  outputDir,
		Trigger:    "manual",
		Attempt:    1,
	}

	return job.Run(ctx)
}

func runArchiveOldTransactions(
	cfg config.Config,
	logger *slog.Logger,
	args []string,
) error {
	if len(args) > 0 {
		return fmt.Errorf(
			"archive_old_transactions tidak menerima flag tambahan",
		)
	}

	location, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		return fmt.Errorf("timezone tidak valid: %w", err)
	}

	db, err := database.Connect(context.Background(), cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("gagal menghubungkan database: %w", err)
	}
	defer db.Close()

	job := &jobs.ArchiveOldTransactions{
		DB:            db,
		Logger:        logger,
		InstanceID:    cfg.InstanceID,
		Timezone:      cfg.Timezone,
		RetentionDays: cfg.ArchiveRetentionDays,
		BatchSize:     cfg.ArchiveBatchSize,
		Trigger:       "manual",
		Attempt:       1,
		ScheduledAt:   time.Now().In(location),
	}

	return job.Run(context.Background())
}

func runCleanupRetention(
	cfg config.Config,
	logger *slog.Logger,
	args []string,
) error {
	jobFlags := flag.NewFlagSet(
		"cleanup_retention",
		flag.ContinueOnError,
	)
	jobFlags.SetOutput(io.Discard)

	dryRun := jobFlags.Bool(
		"dry-run",
		cfg.CleanupDryRun,
		"Simulasi cleanup tanpa menghapus file atau data",
	)

	if err := jobFlags.Parse(args); err != nil {
		return fmt.Errorf("flag cleanup_retention tidak valid: %w", err)
	}

	if jobFlags.NArg() > 0 {
		return fmt.Errorf(
			"argumen tidak dikenal: %s",
			jobFlags.Arg(0),
		)
	}

	location, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		return fmt.Errorf("timezone tidak valid: %w", err)
	}

	ctx := context.Background()

	db, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("gagal menghubungkan database: %w", err)
	}
	defer db.Close()

	outputDir := strings.TrimSpace(
		os.Getenv("REPORT_OUTPUT_DIR"),
	)
	if outputDir == "" {
		outputDir = "output"
	}

	job := &jobs.CleanupRetention{
		DB:                      db,
		Logger:                  logger,
		InstanceID:              cfg.InstanceID,
		Timezone:                cfg.Timezone,
		ReportOutputDir:         outputDir,
		ReportFileRetentionDays: cfg.ReportFileRetentionDays,
		JobRunsRetentionDays:    cfg.JobRunsRetentionDays,
		DryRun:                  *dryRun,
		Trigger:                 "manual",
		Attempt:                 1,
		ScheduledAt:             time.Now().In(location),
	}

	return job.Run(ctx)
}

func runSeed(
	cfg config.Config,
	logger *slog.Logger,
	args []string,
) error {
	seedFlags := flag.NewFlagSet("seed", flag.ContinueOnError)

	stores := seedFlags.Int(
		"stores",
		5,
		"Jumlah toko yang ingin dibuat",
	)

	transactions := seedFlags.Int(
		"transactions",
		200000,
		"Jumlah transaksi yang ingin dibuat",
	)

	days := seedFlags.Int(
		"days",
		180,
		"Rentang hari transaksi",
	)

	if err := seedFlags.Parse(args); err != nil {
		return fmt.Errorf("flag seed tidak valid: %w", err)
	}

	if *stores <= 0 {
		return fmt.Errorf("jumlah stores harus lebih dari 0")
	}

	if *transactions <= 0 {
		return fmt.Errorf("jumlah transactions harus lebih dari 0")
	}

	if *days <= 0 {
		return fmt.Errorf("jumlah days harus lebih dari 0")
	}

	ctx := context.Background()

	db, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("gagal menghubungkan database: %w", err)
	}
	defer db.Close()

	logger.Info(
		"Koneksi database berhasil",
		"event", logging.EventDatabaseConnected,
		"timezone", cfg.Timezone,
	)

	logger.Info(
		"Memulai proses seed",
		"event", logging.EventSeedStarted,
		"total_stores", *stores,
		"total_transactions", *transactions,
		"days", *days,
	)

	storesInserted, err := seed.SeedStores(ctx, db, *stores)
	if err != nil {
		return fmt.Errorf("seed stores gagal: %w", err)
	}

	logger.Info(
		"Seed stores berhasil",
		"event", logging.EventSeedStoresCompleted,
		"rows_affected", storesInserted,
	)

	transactionsInserted, err := seed.SeedTransactions(
		ctx,
		db,
		*transactions,
		*days,
	)
	if err != nil {
		return fmt.Errorf("seed transaksi gagal: %w", err)
	}

	logger.Info(
		"Seed transaksi berhasil",
		"event", logging.EventSeedTransactionsCompleted,
		"rows_affected", transactionsInserted,
	)

	return nil
}
