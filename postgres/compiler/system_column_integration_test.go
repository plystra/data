//go:build integration

package compiler_test

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/plystra/data/postgres/compiler"
)

func TestPostgresSystemNamesOutsideColumnDefinitions(t *testing.T) {
	for _, name := range postgresSystemColumnNames {
		t.Run(name, func(t *testing.T) {
			ctx, backend := checkDatabase(t)
			conn, err := pgx.Connect(ctx, os.Getenv("PLYSTRA_CHECK_DATABASE_URL"))
			if err != nil {
				t.Fatal("connect to isolated database failed")
			}
			defer conn.Close(context.Background())
			members := make([]compiler.SchemaMember, 0)
			for _, scope := range []string{"table", "index", "key", "check", "output"} {
				member := systemNameScopeMember(name, scope)
				member.MemberID = scope + ".records/v1"
				member.Model.Namespace = scope + "_names"
				member.Model.Migrations[0].Snapshot[0].Namespace = member.Model.Namespace
				members = append(members, member)
			}
			artifacts, err := compiler.CompileMigrations(members, "compiler/check", compiler.MigrationHistory{})
			if err != nil {
				t.Fatal(err)
			}
			applyChecks(t, ctx, backend, artifacts)
			queries, err := compiler.CompileQueries(members)
			if err != nil || len(queries) != len(members) {
				t.Fatal("valid scope queries rejected", err)
			}
			for _, query := range queries {
				rows, err := conn.Query(ctx, query.SQL)
				if err != nil {
					t.Fatal(err)
				}
				fields := rows.FieldDescriptions()
				if len(fields) != 1 || fields[0].Name != name || rows.Next() || rows.Err() != nil {
					rows.Close()
					t.Fatalf("system output name changed: %#v", fields)
				}
				rows.Close()
			}
		})
	}
}
