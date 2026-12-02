package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"sales-scheduler/internal/config"
	"sales-scheduler/internal/database"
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
		return fmt.Errorf("subcommand wajib diisi, gunakan: scheduler seed")
	}

	command := os.Args[1]

	switch command {
	case "seed":
		return runSeed(cfg, logger, os.Args[2:])

	default:
		return fmt.Errorf("subcommand tidak dikenal: %s", command)
	}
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
