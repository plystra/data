//go:build integration

package postgres_test

import (
	"errors"
	"testing"

	"github.com/plystra/data/database"
)

func TestPostgresTimestampInfinityRollsBack(t *testing.T) {
	ctx, provider, conn := migrationDatabase(t)
	if _, err := conn.Exec(ctx, "CREATE TABLE timestamp_probe (id bigint)"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"infinity", "-infinity"} {
		t.Run(value, func(t *testing.T) {
			plan := database.Plan{Statements: []database.Statement{
				{ID: "write", SQL: "INSERT INTO timestamp_probe VALUES (1)", Affected: database.ExactAffectedRows(1)},
				{ID: "read", SQL: "SELECT '" + value + "'::timestamptz", ReturnsRows: true, Cardinality: database.CardinalityExactlyOne, ResultColumns: []database.ResultColumn{{Kind: database.ValueTimestamp}}},
			}}
			result, err := provider.Exec(ctx, plan)
			if !errors.Is(err, database.ErrBackend) || len(result.Statements) != 0 {
				t.Fatalf("infinite timestamp was published: %#v, %v", result, err)
			}
			var count int
			if err := conn.QueryRow(ctx, "SELECT count(*) FROM timestamp_probe").Scan(&count); err != nil || count != 0 {
				t.Fatal("timestamp decode failure did not roll back its preceding write", err)
			}
		})
	}
}
