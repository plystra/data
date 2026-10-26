package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/plystra/data/database"
)

func TestExecMutationStatementFailuresRetainIdentity(t *testing.T) {
	for _, test := range []struct {
		name, code string
		want       error
	}{
		{"driver rejection", "23505", database.ErrConflict},
		{"affected-row assertion", "", database.ErrBackend},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider, _ := protocolDatabase(t, test.code, false, false)
			result, err := provider.Exec(context.Background(), database.Plan{Statements: []database.Statement{{
				ID: "guarded-write", SQL: "UPDATE records SET revision = revision + 1", Affected: database.ExactAffectedRows(1),
			}}})
			var failed *database.StatementError
			if !errors.Is(err, test.want) || !errors.As(err, &failed) || failed.StatementID != "guarded-write" || len(result.Statements) != 0 {
				t.Fatalf("mutation failure lost identity or published output: %#v, %v", result, err)
			}
			var driver *pgconn.PgError
			if errors.As(err, &driver) || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "UPDATE") {
				t.Fatal("statement error retained backend payload")
			}
			var translated *database.StatementError
			if !errors.As(fmt.Errorf("domain: %w", err), &translated) || translated != failed {
				t.Fatal("domain wrapping discarded statement identity")
			}
		})
	}
}
