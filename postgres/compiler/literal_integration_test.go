//go:build integration

package compiler_test

import (
	"reflect"
	"testing"

	"github.com/plystra/data/database"
	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestPostgresRetainsHistoricalMixedLiteral(t *testing.T) {
	ctx, backend := checkDatabase(t)
	member, history := literalHistoryFixture(t)
	oldCompiler := history.Artifacts[0].Definition.Compiler
	plan, err := backend.MigrationPlan(ctx, oldCompiler, history.Artifacts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backend.ApplyMigrations(ctx, oldCompiler, plan.PlanDigest, history.Artifacts); err != nil {
		t.Fatal("captured pre-fix SQL could not be applied", err)
	}
	observed, err := backend.MigrationPlan(ctx, oldCompiler, history.Artifacts)
	if err != nil || len(observed.Applied) != 1 {
		t.Fatal("captured history missing", err)
	}
	history.Applied = observed.Applied
	appendLiteralMigration(&member)
	artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/new", history)
	if err != nil || len(artifacts) != 2 || !reflect.DeepEqual(artifacts[0], history.Artifacts[0]) {
		t.Fatal("compiler upgrade changed captured history", err)
	}
	plan, err = backend.MigrationPlan(ctx, "compiler/new", artifacts)
	if err != nil || len(plan.Pending) != 1 {
		t.Fatal("new migration plan rejected", err)
	}
	if _, err := backend.ApplyMigrations(ctx, "compiler/new", plan.PlanDigest, artifacts); err != nil {
		t.Fatal("new migration apply rejected", err)
	}
	member.Model.Tables = []declaration.Table{{ID: "records", Columns: []declaration.Column{{ID: "value", Type: declaration.TypeInt64}, {ID: "label", Type: declaration.TypeString}}}}
	member.Model.Queries = []declaration.Query{{ID: "write", Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "records"},
		Returning: []declaration.Projection{{Column: "value"}, {Column: "label"}},
		Results:   []declaration.ResultField{{ID: "value", Source: "value", Type: declaration.TypeInt64}, {ID: "label", Source: "label", Type: declaration.TypeString}},
	}}
	member.Model.Plans = []declaration.Plan{{ID: "write-plan", Statements: []declaration.PlanStatement{{ID: "write", Query: declaration.Ref{Symbol: "write"}, Cardinality: declaration.CardinalityExactlyOne, Affected: declaration.AffectedRows{Set: true, Min: 1, Max: 1}}}}}
	plans, err := compiler.CompilePlans([]compiler.SchemaMember{member})
	if err != nil || len(plans) != 1 {
		t.Fatal(err)
	}
	result, err := backend.Exec(ctx, plans[0].Plan)
	if err != nil || len(result.Statements) != 1 || len(result.Statements[0].Rows) != 1 || !reflect.DeepEqual(result.Statements[0].Rows[0], []database.Value{database.Int64Argument(7), database.StringArgument("new")}) {
		t.Fatalf("retained or new default changed: %#v, %v", result, err)
	}
	final, err := backend.MigrationPlan(ctx, "compiler/new", artifacts)
	if err != nil || len(final.Applied) != 2 || final.Applied[0] != observed.Applied[0] {
		t.Fatal("applied compiler or artifact identity changed", err)
	}
}
