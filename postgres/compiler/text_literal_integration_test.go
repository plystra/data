//go:build integration

package compiler_test

import (
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/plystra/data/database"
	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestPostgresRejectsCompiledNULTextDefault(t *testing.T) {
	ctx, _ := checkDatabase(t)
	member := textLiteralSchemaMember("before\x00after")
	schema, err := compiler.CompileSchema([]compiler.SchemaMember{member})
	if err == nil {
		conn, err := pgx.Connect(ctx, os.Getenv("PLYSTRA_CHECK_DATABASE_URL"))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		_, pgErr := conn.Exec(ctx, schema.SQL)
		t.Fatalf("compiler accepted NUL text default; generated SQL execution: %v", pgErr)
	}
	if !errors.Is(err, compiler.ErrSchemaCompilation) || schema.SQL != "" {
		t.Fatalf("invalid text produced schema output: %#v, %v", schema, err)
	}
}

func TestPostgresStaticTextLiteralsPreserveTextAndBinary(t *testing.T) {
	for _, text := range []string{"", "O'Reilly\\path\n\t", "\u4f60\u597d"} {
		t.Run(text, func(t *testing.T) {
			ctx, backend := checkDatabase(t)
			member := textLiteralSchemaMember(text)
			migrations, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/text", compiler.MigrationHistory{})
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
				t.Fatalf("static text default, assignment or predicate: %#v, %v", result, err)
			}
			for _, statement := range result.Statements {
				for _, row := range statement.Rows {
					if len(row) != 2 || row[0].Kind != database.ValueString || row[0].String != text || row[1].Kind != database.ValueBytes || string(row[1].Bytes) != string([]byte{0, 39, 255}) {
						t.Fatalf("text or binary literal changed: %#v", row)
					}
				}
			}
		})
	}
}

func textLiteralSchemaMember(text string) compiler.SchemaMember {
	value := declaration.String(text)
	table := declaration.Table{ID: "records", Columns: []declaration.Column{{ID: "value", Type: declaration.TypeString, Default: value}, {ID: "binary", Type: declaration.TypeBytes, Default: declaration.Bytes("0027ff")}}}
	projections := []declaration.Projection{{Column: "value"}, {Column: "binary"}}
	results := []declaration.ResultField{{ID: "value", Source: "value", Type: declaration.TypeString}, {ID: "binary", Source: "binary", Type: declaration.TypeBytes}}
	return compiler.SchemaMember{MemberID: "text.records/v1", Resource: "database.primary", Model: declaration.Model{Namespace: "texts", Tables: []declaration.Table{table},
		Queries: []declaration.Query{
			{ID: "default", Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "records"}, Returning: projections, Results: results},
			{ID: "insert", Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "records"}, Assignments: []declaration.Assignment{{Column: "value", Value: value}}, Returning: projections, Results: results},
			{ID: "read", Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: "records"}, Predicate: declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "value"}, Value: value}, Projection: projections, Results: results},
		},
		Plans: []declaration.Plan{{ID: "write", Statements: []declaration.PlanStatement{
			{ID: "default", Query: declaration.Ref{Symbol: "default"}, Cardinality: declaration.CardinalityExactlyOne, Affected: declaration.AffectedRows{Set: true, Min: 1, Max: 1}},
			{ID: "insert", Query: declaration.Ref{Symbol: "insert"}, Cardinality: declaration.CardinalityExactlyOne, Affected: declaration.AffectedRows{Set: true, Min: 1, Max: 1}},
			{ID: "read", Query: declaration.Ref{Symbol: "read"}, Cardinality: declaration.CardinalityMany},
		}}},
		Migrations: []declaration.Migration{{ID: "initial", Version: 1, Snapshot: []declaration.MigrationSchema{{Namespace: "texts", Tables: []declaration.Table{table}}}, Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "records"}}}}},
	}}
}
