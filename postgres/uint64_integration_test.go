//go:build integration

package postgres_test

import (
	"errors"
	"testing"

	"github.com/plystra/data/database"
)

func TestPostgresUint64DecodeFailureRollsBack(t *testing.T) {
	ctx, provider, conn := migrationDatabase(t)
	if _, err := conn.Exec(ctx, "CREATE TABLE unsigned_probe (id bigint)"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"-1", "1.5", "18446744073709551616", "'NaN'", "'Infinity'", "'-Infinity'"} {
		t.Run(value, func(t *testing.T) {
			plan := database.Plan{Statements: []database.Statement{
				{ID: "write", SQL: "INSERT INTO unsigned_probe VALUES (1)", Affected: database.ExactAffectedRows(1)},
				{ID: "read", SQL: "SELECT " + value + "::numeric", ReturnsRows: true, Cardinality: database.CardinalityExactlyOne, ResultColumns: []database.ResultColumn{{Kind: database.ValueUint64}}},
			}}
			result, err := provider.Exec(ctx, plan)
			if !errors.Is(err, database.ErrBackend) || len(result.Statements) != 0 {
				t.Fatalf("invalid unsigned result was published: %#v, %v", result, err)
			}
			var count int
			if err := conn.QueryRow(ctx, "SELECT count(*) FROM unsigned_probe").Scan(&count); err != nil || count != 0 {
				t.Fatal("unsigned decode failure did not roll back its preceding write", err)
			}
		})
	}
}
