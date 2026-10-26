//go:build integration

package compiler_test

import (
	"os"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5"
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
