//go:build integration

package compiler_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/plystra/data/database"
	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestPostgresForeignKeyTargetsAndIndexOrdering(t *testing.T) {
	for _, test := range []struct {
		name  string
		kind  declaration.ConstraintKind
		index bool
		refs  []string
	}{
		{"primary", declaration.ConstraintPrimaryKey, false, []string{"a", "b"}},
		{"unique", declaration.ConstraintUnique, false, []string{"a", "b"}},
		{"permuted unique", declaration.ConstraintUnique, false, []string{"b", "a"}},
		{"permuted unique index", "", true, []string{"b", "a"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, backend := checkDatabase(t)
			members := foreignKeyMembers(test.kind, []string{"a", "b"}, test.refs, test.index, true)
			schema, err := compiler.CompileSchema(members)
			if err != nil {
				t.Fatal(err)
			}
			conn, err := pgx.Connect(ctx, os.Getenv("PLYSTRA_CHECK_DATABASE_URL"))
			if err != nil {
				t.Fatal("connect to isolated database failed")
			}
			t.Cleanup(func() { _ = conn.Close(context.Background()) })
			if _, err := conn.Exec(ctx, schema.SQL); err != nil {
				t.Fatal("generated foreign-key schema failed", err)
			}
			parentValues := map[string]int64{"a": 10, "b": 20, "c": 30}
			write := func(member compiler.SchemaMember, values map[string]int64) error {
				t.Helper()
				query := declaration.Query{ID: "insert", Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: member.Model.Tables[0].ID}}
				for _, column := range []string{"a", "b", "c"} {
					query.Assignments = append(query.Assignments, declaration.Assignment{Column: column, Value: declaration.Int64(values[column])})
				}
				member.Model.Queries = []declaration.Query{query}
				queries, err := compiler.CompileQueries([]compiler.SchemaMember{member})
				if err != nil {
					t.Fatal(err)
				}
				result, err := backend.Exec(ctx, database.Plan{Statements: []database.Statement{{ID: "insert", SQL: queries[0].SQL, Affected: database.ExactAffectedRows(1)}}})
				if err != nil && len(result.Statements) != 0 {
					t.Fatal("failed foreign-key write returned partial result")
				}
				return err
			}
			if err := write(members[1], parentValues); err != nil {
				t.Fatal("parent insert failed", err)
			}
			childValues := map[string]int64{"a": parentValues[test.refs[0]], "b": parentValues[test.refs[1]], "c": 1}
			if err := write(members[0], childValues); err != nil {
				t.Fatal("valid child rejected", err)
			}
			childValues["a"] = 999
			if err := write(members[0], childValues); !errors.Is(err, database.ErrForeignKey) {
				t.Fatalf("orphan child accepted: %v", err)
			}
		})
	}
}

func TestPostgresForeignKeyScalarCompatibility(t *testing.T) {
	for _, scalar := range []declaration.ScalarType{declaration.TypeBool, declaration.TypeBytes, declaration.TypeFloat64, declaration.TypeInt64, declaration.TypeString, declaration.TypeTimestamp, declaration.TypeUint64, declaration.TypeUUID} {
		t.Run(string(scalar), func(t *testing.T) {
			ctx, _ := checkDatabase(t)
			conn, err := pgx.Connect(ctx, os.Getenv("PLYSTRA_CHECK_DATABASE_URL"))
			if err != nil {
				t.Fatal("connect to isolated database failed")
			}
			t.Cleanup(func() { _ = conn.Close(context.Background()) })
			members := foreignKeyMembers(declaration.ConstraintPrimaryKey, []string{"a"}, []string{"a"}, false, false)
			members[0].Model.Tables[0].Columns = append([]declaration.Column(nil), members[0].Model.Tables[0].Columns...)
			members[1].Model.Tables[0].Columns[0].Type = scalar
			members[0].Model.Tables[0].Columns[0].Type = scalar
			schema, err := compiler.CompileSchema(members)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Exec(ctx, schema.SQL); err != nil {
				t.Fatal("matching scalar FK failed PostgreSQL DDL", err)
			}
		})
	}
	t.Run("mixed column pairing", func(t *testing.T) {
		ctx, _ := checkDatabase(t)
		conn, err := pgx.Connect(ctx, os.Getenv("PLYSTRA_CHECK_DATABASE_URL"))
		if err != nil {
			t.Fatal("connect to isolated database failed")
		}
		t.Cleanup(func() { _ = conn.Close(context.Background()) })
		schema, err := compiler.CompileSchema(mixedForeignKeyMembers())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, schema.SQL); err != nil {
			t.Fatal("mixed-type FK pairing failed PostgreSQL DDL", err)
		}
	})
}

func TestPostgresForeignKeyMigrationIndexOrdering(t *testing.T) {
	ctx, backend := checkDatabase(t)
	member := selfReferencingMember()
	artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/fk", compiler.MigrationHistory{})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := backend.MigrationPlan(ctx, "compiler/fk", artifacts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backend.ApplyMigrations(ctx, "compiler/fk", plan.PlanDigest, artifacts); err != nil {
		t.Fatal("self-referencing migration failed", err)
	}
	observed, err := backend.MigrationPlan(ctx, "compiler/fk", artifacts)
	if err != nil || len(observed.Applied) != 1 || len(observed.Pending) != 0 {
		t.Fatal("successful foreign-key migration missing from history", err)
	}
	retained, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/new", compiler.MigrationHistory{Artifacts: artifacts, Applied: observed.Applied})
	if err != nil || len(retained) != 1 || retained[0].SQL != artifacts[0].SQL || retained[0].Definition.Compiler != "compiler/fk" {
		t.Fatal("foreign-key compiler upgrade rewrote applied SQL", err)
	}
}

func TestPostgresForeignKeyMigrationPrecedingUniqueIndex(t *testing.T) {
	for _, local := range []bool{false, true} {
		t.Run(map[bool]string{false: "imported", true: "local"}[local], func(t *testing.T) {
			ctx, backend := checkDatabase(t)
			members := foreignKeyIndexMigrationMembers(local)
			parent := members[len(members)-1]
			if local {
				parent.Model.Tables = parent.Model.Tables[1:]
				parent.Model.Migrations = nil
			}
			schema, err := compiler.CompileSchema([]compiler.SchemaMember{parent})
			if err != nil {
				t.Fatal(err)
			}
			conn, err := pgx.Connect(ctx, os.Getenv("PLYSTRA_CHECK_DATABASE_URL"))
			if err != nil {
				t.Fatal("connect to isolated database failed")
			}
			t.Cleanup(func() { _ = conn.Close(context.Background()) })
			if _, err := conn.Exec(ctx, schema.SQL); err != nil {
				t.Fatal("initial parent schema failed", err)
			}
			artifacts, err := compiler.CompileMigrations(members, "compiler/fk", compiler.MigrationHistory{})
			if err != nil {
				t.Fatal(err)
			}
			plan, err := backend.MigrationPlan(ctx, "compiler/fk", artifacts)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := backend.ApplyMigrations(ctx, "compiler/fk", plan.PlanDigest, artifacts); err != nil {
				t.Fatal("index and referencing table migration failed", err)
			}
		})
	}
}
