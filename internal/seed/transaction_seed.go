package seed

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand"
	"strings"
	"time"
)

func SeedTransactions(
	ctx context.Context,
	db *sql.DB,
	total int,
	days int,
) (int64, error) {
	start := time.Now()

	if total <= 0 {
		return 0, fmt.Errorf("jumlah transaksi harus lebih dari 0")
	}

	if days <= 0 {
		return 0, fmt.Errorf("jumlah days harus lebih dari 0")
	}

	// Mengambil ID toko yang sudah tersedia.
	rows, err := db.QueryContext(ctx, `
		SELECT id::text
		FROM stores
		ORDER BY code
	`)
	if err != nil {
		return 0, fmt.Errorf("gagal mengambil data stores: %w", err)
	}

	var storeIDs []string

	for rows.Next() {
		var storeID string

		if err := rows.Scan(&storeID); err != nil {
			rows.Close()
			return 0, fmt.Errorf("gagal membaca ID toko: %w", err)
		}

		storeIDs = append(storeIDs, storeID)
	}

	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, fmt.Errorf("gagal membaca daftar toko: %w", err)
	}

	if err := rows.Close(); err != nil {
		return 0, fmt.Errorf("gagal menutup hasil query toko: %w", err)
	}

	if len(storeIDs) == 0 {
		return 0, fmt.Errorf("belum ada toko untuk transaksi")
	}

	// Menyiapkan generator angka acak.
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))

	// Menghitung jumlah transaksi berdasarkan persentase.
	completedCount := total * 90 / 100
	refundedCount := total * 7 / 100
	voidedCount := total - completedCount - refundedCount

	const batchSize = 1000

	// Menggunakan waktu UTC.
	now := time.Now().UTC()
	startTime := now.AddDate(0, 0, -days)
	timeRange := now.Sub(startTime)

	var totalRowsAffected int64

	for start := 0; start < total; start += batchSize {
		end := start + batchSize
		if end > total {
			end = total
		}

		var query strings.Builder
		args := make([]any, 0, (end-start)*5)

		for i := start; i < end; i++ {
			if i > start {
				query.WriteString(",")
			}

			// Menentukan toko secara acak.
			storeID := storeIDs[rng.Intn(len(storeIDs))]

			// Membuat nomor invoice unik.
			invoiceNo := fmt.Sprintf("INV-%08d", i+1)

			// Menghasilkan nominal transaksi antara Rp100,00 dan Rp50.000,00.
			amountCents := rng.Intn(4_990_001) + 10_000
			amount := fmt.Sprintf(
				"%d.%02d",
				amountCents/100,
				amountCents%100,
			)

			// Menentukan status berdasarkan persentase.
			var status string

			switch {
			case i < completedCount:
				status = "completed"
			case i < completedCount+refundedCount:
				status = "refunded"
			default:
				status = "voided"
			}

			// Menentukan waktu transaksi dalam rentang hari.
			transactedAt := startTime.Add(
				time.Duration(rng.Int63n(int64(timeRange))),
			)

			// Membuat placeholder SQL untuk setiap transaksi.
			base := len(args) + 1

			fmt.Fprintf(
				&query,
				"(gen_random_uuid(), $%d::uuid, $%d, $%d::numeric, $%d, $%d)",
				base,
				base+1,
				base+2,
				base+3,
				base+4,
			)

			args = append(
				args,
				storeID,
				invoiceNo,
				amount,
				status,
				transactedAt,
			)
		}

		// Menyimpan satu batch transaksi ke PostgreSQL.
		sqlQuery := `
			INSERT INTO sales_transactions (
				id,
				store_id,
				invoice_no,
				amount,
				status,
				transacted_at
			)
			VALUES ` + query.String() + `
			ON CONFLICT (invoice_no) DO NOTHING
		`

		result, err := db.ExecContext(ctx, sqlQuery, args...)
		if err != nil {
			return totalRowsAffected, fmt.Errorf(
				"gagal memasukkan transaksi batch %d: %w",
				start/batchSize+1,
				err,
			)
		}

		rowsAffected, err := result.RowsAffected()
		if err != nil {
			return totalRowsAffected, fmt.Errorf(
				"gagal menghitung transaksi batch %d: %w",
				start/batchSize+1,
				err,
			)
		}

		totalRowsAffected += rowsAffected
	}

	_ = completedCount
	_ = refundedCount
	_ = voidedCount

	duration := time.Since(start)

	fmt.Printf("Seed selesai dalam: %s\n", duration)

	return totalRowsAffected, nil
}
