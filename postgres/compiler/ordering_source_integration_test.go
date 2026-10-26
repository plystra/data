//go:build integration

package compiler_test

import (
	"reflect"
	"testing"

	"github.com/plystra/data/database"
	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestPostgresOrderingRetainsSourceColumnWithCollidingOutput(t *testing.T) {
	for _, imported := range []bool{false, true} {
		name := "local"
		if imported {
			name = "imported"
		}
		t.Run(name, func(t *testing.T) {
			ctx, backend := checkDatabase(t)
			members, _ := orderingSourceFixture(imported)
			target := &members[len(members)-1]
			target.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
				Snapshot:   []declaration.MigrationSchema{{Namespace: target.Model.Namespace, Tables: target.Model.Tables}},
				Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "records"}}},
			}}
			artifacts, err := compiler.CompileMigrations(members, "compiler/ordering", compiler.MigrationHistory{})
			if err != nil {
				t.Fatal(err)
			}
			applyChecks(t, ctx, backend, artifacts)
			owner := &members[0]
			for _, row := range []struct{ id, score int64 }{{1, 20}, {2, 10}} {
				id := "first"
				if row.id == 2 {
					id = "second"
				}
				owner.Model.Queries = append(owner.Model.Queries, declaration.Query{ID: id, Operation: declaration.OperationInsert, Table: owner.Model.Queries[0].Table,
					Assignments: []declaration.Assignment{{Column: "id", Value: declaration.Int64(row.id)}, {Column: "score", Value: declaration.Int64(row.score)}},
				})
			}
			owner.Model.Plans = []declaration.Plan{{ID: "seed", Statements: []declaration.PlanStatement{
				{ID: "first", Query: declaration.Ref{Symbol: "first"}, Cardinality: declaration.CardinalityNone, Affected: declaration.AffectedRows{Set: true, Min: 1, Max: 1}},
				{ID: "second", Query: declaration.Ref{Symbol: "second"}, Cardinality: declaration.CardinalityNone, Affected: declaration.AffectedRows{Set: true, Min: 1, Max: 1}},
			}}}
			plans, err := compiler.CompilePlans(members)
			if err != nil || len(plans) != 1 {
				t.Fatal(err)
			}
			if _, err := backend.Exec(ctx, plans[0].Plan); err != nil {
				t.Fatal(err)
			}
			for _, test := range []struct {
				direction declaration.OrderingDirection
				offset    uint64
				want      int64
			}{
				{declaration.OrderingAscending, 0, 1}, {declaration.OrderingDescending, 0, 2}, {declaration.OrderingAscending, 1, 2},
			} {
				query := &owner.Model.Queries[0]
				query.Ordering[0].Direction = test.direction
				query.HasOffset, query.Offset = true, test.offset
				owner.Model.Plans = []declaration.Plan{{ID: "read-plan", Statements: []declaration.PlanStatement{{ID: "read", Query: declaration.Ref{Symbol: "read"}, Cardinality: declaration.CardinalityMany}}}}
				plans, err := compiler.CompilePlans(members)
				if err != nil || len(plans) != 1 {
					t.Fatal(err)
				}
				result, err := backend.Exec(ctx, plans[0].Plan)
				if err != nil || len(result.Statements) != 1 || len(result.Statements[0].Rows) != 1 || !reflect.DeepEqual(result.Statements[0].Rows[0], []database.Value{database.Int64Argument(test.want), database.Int64Argument(30 - test.want*10)}) {
					t.Fatalf("direction=%s offset=%d: source ordering changed: %#v, %v", test.direction, test.offset, result, err)
				}
			}
		})
	}
}
