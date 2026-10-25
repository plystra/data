//go:build integration

package compiler_test

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestPostgresIdentifiersPreserveBoundaryNames(t *testing.T) {
	ctx, _ := checkDatabase(t)
	conn, err := pgx.Connect(ctx, os.Getenv("PLYSTRA_CHECK_DATABASE_URL"))
	if err != nil {
		t.Fatal("connect to isolated database failed")
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	member := boundaryIdentifierMember()
	schema, err := compiler.CompileSchema([]compiler.SchemaMember{member})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, schema.SQL); err != nil {
		t.Fatal("63-byte schema names failed PostgreSQL DDL", err)
	}
	var relations []string
	if err := conn.QueryRow(ctx, `SELECT array_agg(c.relname::text ORDER BY c.relname) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=$1`, member.Model.Namespace).Scan(&relations); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(relations, []string{strings.Repeat("i", 63), strings.Repeat("k", 63), strings.Repeat("t", 63)}) {
		t.Fatalf("physical relation names changed: %q", relations)
	}
	var columns, constraints []string
	if err := conn.QueryRow(ctx, `SELECT array_agg(column_name::text ORDER BY ordinal_position) FROM information_schema.columns WHERE table_schema=$1 AND table_name=$2`, member.Model.Namespace, member.Model.Tables[0].ID).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(columns, []string{strings.Repeat("c", 63)}) {
		t.Fatalf("physical column names changed: %q", columns)
	}
	if err := conn.QueryRow(ctx, `SELECT array_agg(c.conname::text ORDER BY c.conname) FROM pg_constraint c JOIN pg_namespace n ON n.oid=c.connamespace WHERE n.nspname=$1`, member.Model.Namespace).Scan(&constraints); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(constraints, []string{strings.Repeat("f", 63), strings.Repeat("h", 63), strings.Repeat("k", 63)}) {
		t.Fatalf("physical constraint names changed: %q", constraints)
	}
	base := member.Model.Queries[0]
	for _, operation := range []declaration.OperationKind{declaration.OperationInsert, declaration.OperationSelect, declaration.OperationUpdate, declaration.OperationDelete} {
		query := base
		query.Operation = operation
		if operation != declaration.OperationSelect {
			query.Returning, query.Projection = query.Projection, nil
			if operation != declaration.OperationDelete {
				query.Assignments = []declaration.Assignment{{Column: columns[0], Value: declaration.Int64(1)}}
			}
			if operation != declaration.OperationInsert {
				query.Predicate = declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: columns[0]}, Value: declaration.Int64(1)}
			}
		}
		member.Model.Queries = []declaration.Query{query}
		queries, err := compiler.CompileQueries([]compiler.SchemaMember{member})
		if err != nil {
			t.Fatal(operation, err)
		}
		rows, err := conn.Query(ctx, queries[0].SQL)
		if err != nil {
			t.Fatal(operation, err)
		}
		fields := rows.FieldDescriptions()
		if len(fields) != 1 || fields[0].Name != strings.Repeat("a", 63) {
			rows.Close()
			t.Fatalf("%s output alias changed: %#v", operation, fields)
		}
		var id int64
		if !rows.Next() {
			t.Fatal(operation, "missing row", rows.Err())
		}
		if err := rows.Scan(&id); err != nil || id != 1 {
			rows.Close()
			t.Fatal(operation, "invalid boundary query output", err)
		}
		if rows.Next() || rows.Err() != nil {
			rows.Close()
			t.Fatal(operation, "unexpected output", rows.Err())
		}
	}
}

func TestPostgresIdentifierScopes(t *testing.T) {
	ctx, _ := checkDatabase(t)
	conn, err := pgx.Connect(ctx, os.Getenv("PLYSTRA_CHECK_DATABASE_URL"))
	if err != nil {
		t.Fatal("connect to isolated database failed")
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	schema, err := compiler.CompileSchema(scopedIdentifierMembers())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, schema.SQL); err != nil {
		t.Fatal("cross-schema indexes or table-local CHECK reuse failed", err)
	}
}

func TestPostgresIdentifierMigrationsPreserveHistory(t *testing.T) {
	ctx, backend := checkDatabase(t)
	member := boundaryIdentifierMember()
	initial, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/names", compiler.MigrationHistory{})
	if err != nil {
		t.Fatal(err)
	}
	applyChecks(t, ctx, backend, initial)
	observed, err := backend.MigrationPlan(ctx, "compiler/names", initial)
	if err != nil || len(observed.Applied) != 1 || len(observed.Pending) != 0 {
		t.Fatal("initial boundary migration history", err)
	}
	member.Model.Migrations = append(member.Model.Migrations, declaration.Migration{ID: "extend", Version: 2,
		Predecessors: []declaration.Ref{{Symbol: member.Model.Migrations[0].ID}}, Snapshot: member.Model.Migrations[0].Snapshot,
		Operations: []declaration.MigrationOperation{
			{Kind: declaration.MigrationAddColumn, Table: declaration.Ref{Symbol: member.Model.Tables[0].ID}, Column: declaration.Column{ID: strings.Repeat("b", 63), Type: declaration.TypeInt64, Nullable: true}},
			{Kind: declaration.MigrationCreateIndex, Table: declaration.Ref{Symbol: member.Model.Tables[0].ID}, Index: declaration.Index{ID: strings.Repeat("j", 63), Columns: []string{member.Model.Tables[0].Columns[0].ID}}},
			{Kind: declaration.MigrationAddConstraint, Table: declaration.Ref{Symbol: member.Model.Tables[0].ID}, Constraint: declaration.Constraint{ID: strings.Repeat("g", 63), Kind: declaration.ConstraintCheck, Check: declaration.Predicate{Kind: declaration.PredicateIsNotNull, Left: declaration.ColumnRef{Column: member.Model.Tables[0].Columns[0].ID}}}},
		},
	})
	upgraded, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/new", compiler.MigrationHistory{Artifacts: initial, Applied: observed.Applied})
	if err != nil || len(upgraded) != 2 || !reflect.DeepEqual(upgraded[0], initial[0]) {
		t.Fatal("boundary migration history changed on compiler upgrade", err)
	}
	applyChecks(t, ctx, backend, upgraded)
	final, err := backend.MigrationPlan(ctx, "compiler/new", upgraded)
	if err != nil || len(final.Applied) != 2 || len(final.Pending) != 0 || final.Applied[0] != observed.Applied[0] {
		t.Fatal("additive boundary migration or retained history failed", err)
	}
}

func TestPostgresHistoricalLongIdentifierRetention(t *testing.T) {
	ctx, backend := checkDatabase(t)
	member, history := identifierHistoryFixture(t)
	applyChecks(t, ctx, backend, history.Artifacts)
	observed, err := backend.MigrationPlan(ctx, "compiler/new", history.Artifacts)
	if err != nil || !reflect.DeepEqual(observed.Applied, history.Applied) || len(observed.Pending) != 0 {
		t.Fatal("captured old compiler history differs from PostgreSQL", err)
	}
	history.Applied = observed.Applied
	retained, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/new", history)
	if err != nil || !reflect.DeepEqual(retained, history.Artifacts) {
		t.Fatal("compiler upgrade rejected or rewrote applied long-name artifact", err)
	}
	final, err := backend.MigrationPlan(ctx, "compiler/new", retained)
	if err != nil || !reflect.DeepEqual(final.Applied, observed.Applied) || len(final.Pending) != 0 {
		t.Fatal("retained long-name history drifted", err)
	}
}
