package compiler_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	postgres "github.com/plystra/data/postgres/compiler"
)

var timestampLiteralCases = []struct{ text, sql string }{
	{"0001-01-01T00:00:00Z", "'0001-01-01T00:00:00Z'::timestamptz"},
	{"1969-12-31T23:59:59.999999999Z", "'1969-12-31T23:59:59.999999Z'::timestamptz"},
	{"2026-10-25T12:34:56.123456789+09:00", "'2026-10-25T03:34:56.123456Z'::timestamptz"},
	{"0000-02-29T12:00:00Z", "'0001-02-29T12:00:00Z BC'::timestamptz"},
	{"0000-01-01T00:00:00+01:00", "'0002-12-31T23:00:00Z BC'::timestamptz"},
	{"9999-12-31T23:59:59-01:00", "'10000-01-01T00:59:59Z'::timestamptz"},
	{"2000-01-01T00:00:00+24:00", "'1999-12-31T00:00:00Z'::timestamptz"},
	{"2000-01-01T00:00:00+00:60", "'1999-12-31T23:00:00Z'::timestamptz"},
}

func timestampLiteralSchemaMember(text string) postgres.SchemaMember {
	return literalSchemaMember(declaration.TypeTimestamp, declaration.Timestamp(text), declaration.Timestamp("2001-01-01T00:00:00Z"), declaration.Timestamp("2000-01-01T00:00:00Z"))
}

func TestCompileTimestampLiterals(t *testing.T) {
	for _, test := range timestampLiteralCases {
		t.Run(test.text, func(t *testing.T) {
			member := timestampLiteralSchemaMember(test.text)
			schema, err := postgres.CompileSchema([]postgres.SchemaMember{member})
			if err != nil || !strings.Contains(schema.SQL, "TIMESTAMPTZ NOT NULL DEFAULT "+test.sql) || !strings.Contains(schema.SQL, `CHECK ("identity" <> '2000-01-01T00:00:00Z'::timestamptz)`) {
				t.Fatalf("timestamp schema: %s, %v", schema.SQL, err)
			}
			again, err := postgres.CompileSchema([]postgres.SchemaMember{member})
			if err != nil || !reflect.DeepEqual(schema, again) {
				t.Fatal("timestamp schema is not deterministic", err)
			}
			migrations, err := postgres.CompileMigrations([]postgres.SchemaMember{member}, "compiler/timestamp", postgres.MigrationHistory{})
			if err != nil || len(migrations) != 1 || !strings.Contains(migrations[0].SQL, test.sql) {
				t.Fatal("migration omitted timestamp default", err)
			}
			queries, err := postgres.CompileQueries([]postgres.SchemaMember{member})
			if err != nil {
				t.Fatal(err)
			}
			for _, query := range queries {
				if strings.HasSuffix(query.Path, "/insert.sql") && !strings.Contains(query.SQL, test.sql) || strings.HasSuffix(query.Path, "/read.sql") && !strings.Contains(query.SQL, `WHERE "identity" = `+test.sql) {
					t.Fatal("query omitted timestamp literal", query.SQL)
				}
			}
			plans, err := postgres.CompilePlans([]postgres.SchemaMember{member})
			if err != nil || len(plans) != 2 || len(plans[0].Plan.Statements[1].Args) != 0 || !strings.Contains(plans[0].Plan.Statements[1].SQL, test.sql) {
				t.Fatal("atomic plan omitted timestamp literal", err)
			}
			member.Model.Migrations = append(member.Model.Migrations, declaration.Migration{ID: "extra", Version: 2, Predecessors: []declaration.Ref{{Symbol: "initial"}}, Snapshot: member.Model.Migrations[0].Snapshot, Operations: []declaration.MigrationOperation{
				{Kind: declaration.MigrationAddColumn, Table: declaration.Ref{Symbol: "records"}, Column: declaration.Column{ID: "extra", Type: declaration.TypeTimestamp, Default: declaration.Timestamp(test.text)}},
			}})
			added, err := postgres.CompileMigrations([]postgres.SchemaMember{member}, "compiler/timestamp", postgres.MigrationHistory{})
			if err != nil || len(added) != 2 || !strings.Contains(added[1].SQL, `ADD COLUMN "extra" TIMESTAMPTZ NOT NULL DEFAULT `+test.sql) || !reflect.DeepEqual(migrations[0], added[0]) {
				t.Fatal("ADD COLUMN timestamp default or frozen initial migration changed", err)
			}
		})
	}
}
