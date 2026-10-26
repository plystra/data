//go:build integration

package compiler_test

import (
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/plystra/data/database"
	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestPostgresPrimaryKeyDeclarations(t *testing.T) {
	ctx, _ := checkDatabase(t)
	conn, err := pgx.Connect(ctx, os.Getenv("PLYSTRA_CHECK_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	member := primaryKeyMember()
	artifact, err := compiler.CompileSchema([]compiler.SchemaMember{member})
	if err == nil {
		_, backendErr := conn.Exec(ctx, artifact.SQL)
		t.Fatalf("multiple primary keys accepted; executing generated SQL: %v", backendErr)
	}
	member.Model.Tables[0].Constraints[0].Columns = []string{"other", "id"}
	member.Model.Tables[0].Constraints[1].Kind = declaration.ConstraintUnique
	member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
		Snapshot:   []declaration.MigrationSchema{{Namespace: "keys", Tables: member.Model.Tables}},
		Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "records"}}},
	}}
	artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/keys", compiler.MigrationHistory{})
	if err != nil || len(artifacts) != 1 {
		t.Fatal("valid composite migration rejected", err)
	}
	if _, err := conn.Exec(ctx, artifacts[0].SQL); err != nil {
		t.Fatal("valid primary and unique keys failed PostgreSQL", err)
	}
	var columns []string
	if err := conn.QueryRow(ctx, `SELECT array_agg(a.attname::text ORDER BY k.ord)
FROM pg_constraint c JOIN pg_class t ON t.oid=c.conrelid JOIN pg_namespace n ON n.oid=t.relnamespace
CROSS JOIN LATERAL unnest(c.conkey) WITH ORDINALITY k(attnum,ord)
JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum=k.attnum
WHERE n.nspname='keys' AND t.relname='records' AND c.contype='p'`).Scan(&columns); err != nil || len(columns) != 2 || columns[0] != "other" || columns[1] != "id" {
		t.Fatalf("composite primary-key order changed: %v, %v", columns, err)
	}
}

func TestPostgresRepeatedKeyColumns(t *testing.T) {
	ctx, _ := checkDatabase(t)
	conn, err := pgx.Connect(ctx, os.Getenv("PLYSTRA_CHECK_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	for _, kind := range []declaration.ConstraintKind{declaration.ConstraintPrimaryKey, declaration.ConstraintUnique} {
		t.Run(string(kind), func(t *testing.T) {
			member := primaryKeyMember()
			member.Model.Tables[0].Constraints = []declaration.Constraint{{ID: "records-key", Kind: kind, Columns: []string{"id", "other", "id"}}}
			artifact, err := compiler.CompileSchema([]compiler.SchemaMember{member})
			if err == nil {
				_, backendErr := conn.Exec(ctx, artifact.SQL)
				t.Fatalf("repeated key columns accepted; executing generated SQL: %v", backendErr)
			}
		})
	}
	member := primaryKeyMember()
	member.Model.Tables[0].Constraints[0].Columns = []string{"other", "id"}
	member.Model.Tables[0].Constraints[1].Kind = declaration.ConstraintUnique
	member.Model.Tables[0].Indexes = []declaration.Index{{ID: "repeated-index", Columns: []string{"id", "id"}, Unique: true}}
	member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
		Snapshot:   []declaration.MigrationSchema{{Namespace: "keys", Tables: member.Model.Tables}},
		Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "records"}}},
	}}
	artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/keys", compiler.MigrationHistory{})
	if err != nil || len(artifacts) != 1 {
		t.Fatal("valid keys and repeated index rejected", err)
	}
	if _, err := conn.Exec(ctx, artifacts[0].SQL); err != nil {
		t.Fatal("valid keys and repeated index failed PostgreSQL", err)
	}
	rows, err := conn.Query(ctx, `SELECT c.conname, array_agg(a.attname::text ORDER BY k.ord)
FROM pg_constraint c JOIN pg_class t ON t.oid=c.conrelid JOIN pg_namespace n ON n.oid=t.relnamespace
CROSS JOIN LATERAL unnest(c.conkey) WITH ORDINALITY k(attnum,ord)
JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum=k.attnum
WHERE n.nspname='keys' AND t.relname='records' AND c.contype IN ('p','u') GROUP BY c.conname`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	keys := map[string][]string{}
	for rows.Next() {
		var name string
		var columns []string
		if err := rows.Scan(&name, &columns); err != nil {
			t.Fatal(err)
		}
		keys[name] = columns
	}
	if err := rows.Err(); err != nil || !reflect.DeepEqual(keys, map[string][]string{"records-key": {"other", "id"}, "other-key": {"other"}}) {
		t.Fatalf("key column order changed: %v, %v", keys, err)
	}
}

func TestPostgresRetainsHistoricalNullablePrimaryKey(t *testing.T) {
	ctx, backend := checkDatabase(t)
	member, history := nullablePrimaryKeyHistory(t)
	if artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/new", compiler.MigrationHistory{}); !errors.Is(err, compiler.ErrSchemaCompilation) || len(artifacts) != 0 {
		t.Fatalf("fresh nullable key emitted artifacts: %#v, %v", artifacts, err)
	}
	oldCompiler := history.Artifacts[0].Definition.Compiler
	plan, err := backend.MigrationPlan(ctx, oldCompiler, history.Artifacts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backend.ApplyMigrations(ctx, oldCompiler, plan.PlanDigest, history.Artifacts); err != nil {
		t.Fatal("captured pre-fix primary-key SQL failed", err)
	}
	observed, err := backend.MigrationPlan(ctx, oldCompiler, history.Artifacts)
	if err != nil || len(observed.Applied) != 1 {
		t.Fatal("captured primary-key history missing", err)
	}
	history.Applied = observed.Applied
	conn, err := pgx.Connect(ctx, os.Getenv("PLYSTRA_CHECK_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var required int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_attribute
WHERE attrelid='keys.records'::regclass AND attname IN ('id','other') AND attnotnull`).Scan(&required); err != nil || required != 2 {
		t.Fatalf("historical primary key did not make both columns required: %d, %v", required, err)
	}
	appendPrimaryKeyMigration(&member)
	artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/new", history)
	if err != nil || len(artifacts) != 2 || !reflect.DeepEqual(artifacts[0], history.Artifacts[0]) {
		t.Fatal("compiler upgrade changed historical key", err)
	}
	plan, err = backend.MigrationPlan(ctx, "compiler/new", artifacts)
	if err != nil || len(plan.Pending) != 1 {
		t.Fatal("additive upgrade rejected", err)
	}
	if _, err := backend.ApplyMigrations(ctx, "compiler/new", plan.PlanDigest, artifacts); err != nil {
		t.Fatal("additive upgrade failed", err)
	}
	member.Model.Tables = []declaration.Table{{ID: "records", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}, {ID: "other", Type: declaration.TypeInt64}, {ID: "label", Type: declaration.TypeString, Nullable: true}},
		Constraints: []declaration.Constraint{{ID: "records-key", Kind: declaration.ConstraintPrimaryKey, Columns: []string{"other", "id"}}},
	}}
	member.Model.Queries = []declaration.Query{{ID: "write", Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "records"},
		Assignments: []declaration.Assignment{{Column: "id", Value: declaration.Int64(7)}, {Column: "other", Value: declaration.Int64(8)}, {Column: "label", SetNull: true}},
		Returning:   []declaration.Projection{{Column: "id"}, {Column: "other"}, {Column: "label"}},
		Results:     []declaration.ResultField{{ID: "id", Source: "id", Type: declaration.TypeInt64}, {ID: "other", Source: "other", Type: declaration.TypeInt64}, {ID: "label", Source: "label", Type: declaration.TypeString, Nullable: true}},
	}}
	member.Model.Plans = []declaration.Plan{{ID: "write-plan", Statements: []declaration.PlanStatement{{ID: "write", Query: declaration.Ref{Symbol: "write"}, Cardinality: declaration.CardinalityExactlyOne, Affected: declaration.AffectedRows{Set: true, Min: 1, Max: 1}}}}}
	plans, err := compiler.CompilePlans([]compiler.SchemaMember{member})
	if err != nil || len(plans) != 1 {
		t.Fatal("correct current primary-key model rejected", err)
	}
	result, err := backend.Exec(ctx, plans[0].Plan)
	if err != nil || len(result.Statements) != 1 || len(result.Statements[0].Rows) != 1 || !reflect.DeepEqual(result.Statements[0].Rows[0], []database.Value{database.Int64Argument(7), database.Int64Argument(8), database.NullArgument()}) {
		t.Fatalf("corrected key or nullable non-key write failed: %#v, %v", result, err)
	}
	final, err := backend.MigrationPlan(ctx, "compiler/new", artifacts)
	if err != nil || len(final.Applied) != 2 || final.Applied[0] != observed.Applied[0] {
		t.Fatal("upgrade rewrote historical identity", err)
	}
}
