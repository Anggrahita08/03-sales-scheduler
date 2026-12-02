package jobs

import (
	"encoding/csv"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

func writeDailySalesCSV(
	outputPath string,
	summaries []salesSummary,
) error {
	outputDir := filepath.Dir(outputPath)

	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return fmt.Errorf("gagal membuat folder laporan: %w", err)
	}

	tempFile, err := os.CreateTemp(
		outputDir,
		".daily-sales-*.tmp",
	)
	if err != nil {
		return fmt.Errorf("gagal membuat file sementara: %w", err)
	}

	tempPath := tempFile.Name()

	defer func() {
		os.Remove(tempPath)
	}()

	writer := csv.NewWriter(tempFile)

	header := []string{
		"report_date",
		"store_code",
		"store_name",
		"completed_count",
		"completed_amount",
		"refunded_count",
		"refunded_amount",
		"net_amount",
	}

	if err := writer.Write(header); err != nil {
		tempFile.Close()
		return fmt.Errorf("gagal menulis header CSV: %w", err)
	}

	var totalCompletedCount int64
	var totalRefundedCount int64

	totalCompletedAmount := new(big.Rat)
	totalRefundedAmount := new(big.Rat)
	totalNetAmount := new(big.Rat)

	for _, summary := range summaries {
		completedAmount, err := parseMoney(summary.CompletedAmount)
		if err != nil {
			tempFile.Close()
			return fmt.Errorf("completed_amount toko %s tidak valid: %w", summary.StoreCode, err)
		}

		refundedAmount, err := parseMoney(summary.RefundedAmount)
		if err != nil {
			tempFile.Close()
			return fmt.Errorf("refunded_amount toko %s tidak valid: %w", summary.StoreCode, err)
		}

		netAmount, err := parseMoney(summary.NetAmount)
		if err != nil {
			tempFile.Close()
			return fmt.Errorf("net_amount toko %s tidak valid: %w", summary.StoreCode, err)
		}

		record := []string{
			formatReportDate(summary.ReportDate),
			summary.StoreCode,
			summary.StoreName,
			strconv.FormatInt(summary.CompletedCount, 10),
			completedAmount.FloatString(2),
			strconv.FormatInt(summary.RefundedCount, 10),
			refundedAmount.FloatString(2),
			netAmount.FloatString(2),
		}

		if err := writer.Write(record); err != nil {
			tempFile.Close()
			return fmt.Errorf("gagal menulis data toko %s: %w", summary.StoreCode, err)
		}

		totalCompletedCount += summary.CompletedCount
		totalRefundedCount += summary.RefundedCount

		totalCompletedAmount.Add(totalCompletedAmount, completedAmount)
		totalRefundedAmount.Add(totalRefundedAmount, refundedAmount)
		totalNetAmount.Add(totalNetAmount, netAmount)
	}

	totalRecord := []string{
		formatReportDate(summaryReportDate(summaries)),
		"TOTAL",
		"",
		strconv.FormatInt(totalCompletedCount, 10),
		totalCompletedAmount.FloatString(2),
		strconv.FormatInt(totalRefundedCount, 10),
		totalRefundedAmount.FloatString(2),
		totalNetAmount.FloatString(2),
	}

	if err := writer.Write(totalRecord); err != nil {
		tempFile.Close()
		return fmt.Errorf("gagal menulis baris TOTAL: %w", err)
	}

	writer.Flush()

	if err := writer.Error(); err != nil {
		tempFile.Close()
		return fmt.Errorf("gagal menyelesaikan penulisan CSV: %w", err)
	}

	if err := tempFile.Sync(); err != nil {
		tempFile.Close()
		return fmt.Errorf("gagal menyimpan file sementara: %w", err)
	}

	if err := tempFile.Close(); err != nil {
		return fmt.Errorf("gagal menutup file sementara: %w", err)
	}

	if err := os.Rename(tempPath, outputPath); err != nil {
		return fmt.Errorf("gagal memindahkan file sementara ke file akhir: %w", err)
	}

	return nil
}

func parseMoney(value string) (*big.Rat, error) {
	amount, ok := new(big.Rat).SetString(value)
	if !ok {
		return nil, fmt.Errorf("format angka uang tidak valid: %s", value)
	}

	return amount, nil
}

func summaryReportDate(summaries []salesSummary) string {
	if len(summaries) == 0 {
		return ""
	}

	return summaries[0].ReportDate
}

func formatReportDate(value string) string {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return value
	}

	return parsed.Format("2006-01-02")
}
