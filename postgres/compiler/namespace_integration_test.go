//go:build integration

package compiler_test

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/plystra/data/postgres/compiler"
)

func TestPostgresNamespacesPreserveSupportedNames(t *testing.T) {
	for _, namespace := range []string{"pg", "pgrecords", "app_pg", "pgx_records", "public"} {
		t.Run(namespace, func(t *testing.T) {
			ctx, backend := checkDatabase(t)
			conn, err := pgx.Connect(ctx, os.Getenv("PLYSTRA_CHECK_DATABASE_URL"))
			if err != nil {
				t.Fatal("connect to isolated database failed")
			}
			defer conn.Close(context.Background())
			member := namespaceMember(namespace)
			artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/names", compiler.MigrationHistory{})
			if err != nil {
				t.Fatal(err)
			}
			applyChecks(t, ctx, backend, artifacts)
			queries, err := compiler.CompileQueries([]compiler.SchemaMember{member})
			if err != nil {
				t.Fatal(err)
			}
			rows, err := conn.Query(ctx, queries[0].SQL)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			fields := rows.FieldDescriptions()
			if len(fields) != 1 || fields[0].Name != "pg-value" || rows.Next() || rows.Err() != nil {
				t.Fatal("supported namespace query changed")
			}
		})
	}
}
