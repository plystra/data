//go:build integration

package compiler_test

import (
	"errors"
	"testing"
	"time"

	"github.com/plystra/data/database"
	"github.com/plystra/data/postgres/compiler"
)

func TestPostgresTimestampLiteralsAndRollback(t *testing.T) {
	for _, test := range timestampLiteralCases {
		t.Run(test.text, func(t *testing.T) {
			ctx, backend := checkDatabase(t)
			member := timestampLiteralSchemaMember(test.text)
			migrations, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/timestamp", compiler.MigrationHistory{})
			if err != nil {
				t.Fatal(err)
			}
			applyChecks(t, ctx, backend, migrations)
			plans, err := compiler.CompilePlans([]compiler.SchemaMember{member})
			if err != nil {
				t.Fatal(err)
			}
			result, err := backend.Exec(ctx, plans[0].Plan)
			if err != nil || len(result.Statements) != 3 || len(result.Statements[2].Rows) != 2 {
				t.Fatalf("timestamp default, INSERT or predicate: %#v, %v", result, err)
			}
			parsed, err := time.Parse(time.RFC3339Nano, test.text)
			if err != nil {
				t.Fatal(err)
			}
			want := database.TimestampArgument(parsed).Timestamp
			for _, statement := range result.Statements {
				for _, row := range statement.Rows {
					if len(row) != 2 || row[0].Kind != database.ValueTimestamp || !row[0].Timestamp.Equal(want) || row[0].Timestamp.Location() != time.UTC || row[1].Kind != database.ValueNull {
						t.Fatalf("timestamp precision, timezone or NULL changed: %#v", row)
					}
				}
			}
			failed, err := backend.Exec(ctx, plans[1].Plan)
			if !errors.Is(err, database.ErrBackend) || len(failed.Statements) != 0 {
				t.Fatalf("timestamp CHECK accepted invalid write or returned partial result: %#v, %v", failed, err)
			}
			after, err := backend.Exec(ctx, database.Plan{Statements: plans[0].Plan.Statements[2:]})
			if err != nil || len(after.Statements[0].Rows) != 2 {
				t.Fatal("timestamp literal UPDATE survived later failure", err)
			}
			updated, err := backend.Exec(ctx, database.Plan{Statements: plans[1].Plan.Statements[:1]})
			if err != nil || len(updated.Statements[0].Rows) != 1 || !updated.Statements[0].Rows[0][0].Timestamp.Equal(time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)) {
				t.Fatal("timestamp literal UPDATE failed", err)
			}
		})
	}
}

func TestCompileTimestampLiteralProvidersPostgresIntegration(t *testing.T) {
	checkLiteralProviders(t, func() compiler.SchemaMember {
		return timestampLiteralSchemaMember("2026-10-25T12:34:56.123456789+09:00")
	}, "package contract\nimport (\"context\"; \"time\")\ntype Request struct{}\ntype Row struct { Identity time.Time; Optional *time.Time }\ntype Resource interface { Default(context.Context, Request) (Row, error); Insert(context.Context, Request) (Row, error); Read(context.Context, Request) ([]Row, error); Update(context.Context, Request) (Row, error) }\n", "timestampliteral")
}
