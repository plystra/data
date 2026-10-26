package compiler_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func ungroupedHavingMember() compiler.SchemaMember {
	return compiler.SchemaMember{MemberID: "records.member/v1", Resource: "database.primary", Model: declaration.Model{
		Namespace: "records",
		Tables: []declaration.Table{{ID: "items", Columns: []declaration.Column{
			{ID: "id", Type: declaration.TypeInt64}, {ID: "score", Type: declaration.TypeInt64, Nullable: true},
		}}},
		Queries: []declaration.Query{{ID: "guard", Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: "items"},
			Parameters: []declaration.Parameter{{ID: "expected", Type: declaration.TypeInt64}},
			Projection: []declaration.Projection{{Aggregate: declaration.AggregateCount, Alias: "rows"}},
			Results:    []declaration.ResultField{{ID: "rows", Source: "rows", Type: declaration.TypeInt64}},
			Having: declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "rows"},
				Value: declaration.Value{Kind: declaration.TypeInt64, Set: true, Parameter: "expected"}},
		}},
	}}
}

func TestCompileQueriesUngroupedHaving(t *testing.T) {
	member := ungroupedHavingMember()
	before, err := declaration.DigestModel(member.Model)
	if err != nil {
		t.Fatal(err)
	}
	first, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || len(first) != 1 {
		t.Fatalf("ungrouped HAVING rejected: %#v, %v", first, err)
	}
	if !strings.Contains(first[0].SQL, `SELECT COUNT(*) AS "rows" FROM "records"."items" HAVING COUNT(*) = $1;`) {
		t.Fatalf("ungrouped HAVING SQL: %s", first[0].SQL)
	}
	second, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Fatal("ungrouped HAVING compilation is not deterministic", err)
	}
	after, err := declaration.DigestModel(member.Model)
	if err != nil || before != after || len(member.Model.Queries[0].GroupBy) != 0 {
		t.Fatal("compilation changed authored intent", err)
	}
}

func TestCompileQueriesUngroupedHavingRejectsInvalidIntent(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*declaration.Query)
	}{
		{"ordinary projection", func(q *declaration.Query) { q.Projection[0] = declaration.Projection{Column: "id", Alias: "rows"} }},
		{"mixed projection", func(q *declaration.Query) {
			q.Projection = append(q.Projection, declaration.Projection{Column: "id"})
			q.Results = append(q.Results, declaration.ResultField{ID: "id", Source: "id", Type: declaration.TypeInt64})
		}},
		{"ordering", func(q *declaration.Query) {
			q.Ordering = []declaration.Ordering{{Column: "id", Direction: declaration.OrderingAscending}}
		}},
		{"literal limit", func(q *declaration.Query) { q.HasLimit = true }},
		{"parameter limit", func(q *declaration.Query) { q.LimitParameter = "expected" }},
		{"offset", func(q *declaration.Query) { q.HasOffset = true }},
		{"wrong parameter type", func(q *declaration.Query) {
			q.Parameters[0].Type = declaration.TypeString
			q.Having.Value.Kind = declaration.TypeString
		}},
		{"unprojected output", func(q *declaration.Query) { q.Having.Left.Column = "score" }},
		{"qualified output", func(q *declaration.Query) { q.Having.Left.Table.Symbol = "items" }},
		{"ignored parameter", func(q *declaration.Query) { q.Having.Right.Column = "rows"; q.Having.Value.Set = false }},
		{"missing aggregate", func(q *declaration.Query) { q.Projection = nil; q.Results = nil }},
		{"mutation", func(q *declaration.Query) {
			q.Operation = declaration.OperationInsert
			q.Projection = nil
			q.Results = nil
			q.Assignments = []declaration.Assignment{{Column: "id", Value: declaration.Int64(1)}}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			member := ungroupedHavingMember()
			test.edit(&member.Model.Queries[0])
			artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member})
			if !errors.Is(err, compiler.ErrQueryCompilation) || len(artifacts) != 0 {
				t.Fatalf("invalid intent returned artifacts: %#v, %v", artifacts, err)
			}
		})
	}
}
