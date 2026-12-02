package seed

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

type Store struct {
	Code string
	Name string
	City string
}

var defaultStores = []Store{
	{Code: "JKT-01", Name: "Jakarta Central", City: "Jakarta"},
	{Code: "BDG-01", Name: "Bandung Store", City: "Bandung"},
	{Code: "SBY-01", Name: "Surabaya Store", City: "Surabaya"},
	{Code: "MLG-01", Name: "Malang Store", City: "Malang"},
	{Code: "YGY-01", Name: "Yogyakarta Store", City: "Yogyakarta"},
}

func SeedStores(ctx context.Context, db *sql.DB, total int) (int64, error) {
	if total <= 0 {
		return 0, fmt.Errorf("jumlah stores harus lebih dari 0")
	}

	var query strings.Builder
	args := make([]any, 0, total*3)

	query.WriteString(`
		INSERT INTO stores (id, code, name, city)
		VALUES
	`)

	for i := 0; i < total; i++ {
		if i > 0 {
			query.WriteString(",")
		}

		var store Store

		if i < len(defaultStores) {
			store = defaultStores[i]
		} else {
			store = Store{
				Code: fmt.Sprintf("STR-%03d", i+1),
				Name: fmt.Sprintf("Store %03d", i+1),
				City: "Other",
			}
		}

		base := len(args) + 1

		fmt.Fprintf(
			&query,
			"(gen_random_uuid(), $%d, $%d, $%d)",
			base,
			base+1,
			base+2,
		)

		args = append(args, store.Code, store.Name, store.City)
	}

	query.WriteString(`
		ON CONFLICT (code) DO NOTHING
	`)

	result, err := db.ExecContext(ctx, query.String(), args...)
	if err != nil {
		return 0, fmt.Errorf("gagal melakukan seed stores: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("gagal menghitung stores yang dimasukkan: %w", err)
	}

	return rowsAffected, nil
}
