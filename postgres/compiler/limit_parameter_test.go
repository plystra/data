package compiler_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestCompileQueriesParameterLimit(t *testing.T) {
	member := parameterLimitMember()
	before, err := member.Digest()
	if err != nil {
		t.Fatal(err)
	}
	compile := func(member declaration.Member[struct{}]) []compiler.QueryArtifact {
		t.Helper()
		model, err := member.Normalize()
		if err != nil {
			t.Fatal(err)
		}
		artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{{MemberID: "pages.member/v1", Resource: "database.primary", Model: model}})
		if err != nil {
			t.Fatal(err)
		}
		return artifacts
	}
	artifacts := compile(member)
	if len(artifacts) != 1 || !strings.Contains(artifacts[0].SQL, `WHERE "id" > $2 ORDER BY "id" ASC LIMIT $1;`) {
		t.Fatalf("parameterized limit: %#v", artifacts)
	}
	member.Queries[0].Parameters[0], member.Queries[0].Parameters[1] = member.Queries[0].Parameters[1], member.Queries[0].Parameters[0]
	if !reflect.DeepEqual(artifacts, compile(member)) {
		t.Fatal("authored parameter order changed SQL or its identity")
	}
	after, err := member.Digest()
	if err != nil || before != after {
		t.Fatalf("compilation changed member identity: %s, %s, %v", before, after, err)
	}
	member.Queries[0].LimitParameter = ""
	member.Queries[0].HasLimit, member.Queries[0].Limit = true, 2
	member.Queries[0].Parameters = member.Queries[0].Parameters[:1]
	if got := compile(member)[0].SQL; !strings.Contains(got, `WHERE "id" > $1 ORDER BY "id" ASC LIMIT 2;`) {
		t.Fatalf("literal limit changed: %s", got)
	}
}

func TestParameterLimitRejectsInvalidDeclarations(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*declaration.Query)
	}{
		{"missing parameter", func(query *declaration.Query) { query.LimitParameter = "missing" }},
		{"unsigned parameter", func(query *declaration.Query) { query.Parameters[0].Type = declaration.TypeUint64 }},
		{"string parameter", func(query *declaration.Query) { query.Parameters[0].Type = declaration.TypeString }},
		{"mixed literal zero", func(query *declaration.Query) { query.HasLimit = true }},
		{"mixed literal value", func(query *declaration.Query) { query.Limit = 1 }},
		{"insert", func(query *declaration.Query) {
			query.Operation, query.Method, query.Cardinality = declaration.OperationInsert, "", ""
			query.Projection, query.Results, query.Ordering = nil, nil, nil
			query.Predicate = declaration.Predicate{}
			query.Assignments = []declaration.Assignment{{Column: "id", Value: declaration.Int64(1)}}
		}},
		{"update", func(query *declaration.Query) {
			query.Operation, query.Method, query.Cardinality = declaration.OperationUpdate, "", ""
			query.Projection, query.Results, query.Ordering = nil, nil, nil
			query.Assignments = []declaration.Assignment{{Column: "id", Value: declaration.Int64(1)}}
		}},
		{"delete", func(query *declaration.Query) {
			query.Operation, query.Method, query.Cardinality = declaration.OperationDelete, "", ""
			query.Projection, query.Results, query.Ordering = nil, nil, nil
		}},
		{"ungrouped aggregate", func(query *declaration.Query) {
			query.Projection = []declaration.Projection{{Aggregate: declaration.AggregateCount, Alias: "total"}}
			query.Results = []declaration.ResultField{{ID: "total", Source: "total", GoField: "Total", Type: declaration.TypeInt64}}
			query.Ordering = nil
		}},
		{"group missing key order", func(query *declaration.Query) {
			query.GroupBy = []declaration.ColumnRef{{Column: "id"}}
			query.Projection = append(query.Projection, declaration.Projection{Aggregate: declaration.AggregateCount, Alias: "total"})
			query.Results = append(query.Results, declaration.ResultField{ID: "total", Source: "total", GoField: "Total", Type: declaration.TypeInt64})
			query.Ordering = []declaration.Ordering{{Column: "total", Direction: declaration.OrderingDescending}}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			member := parameterLimitMember()
			test.edit(&member.Queries[0])
			if _, err := member.Normalize(); err == nil {
				t.Fatal("invalid parameter bound normalized")
			}
			artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{{MemberID: "pages.member/v1", Resource: "database.primary", Model: declaration.Model{
				Namespace: member.Namespace, Tables: member.Tables, Queries: member.Queries,
			}}})
			if !errors.Is(err, compiler.ErrQueryCompilation) || len(artifacts) != 0 {
				t.Fatalf("invalid bound returned artifacts: %#v, %v", artifacts, err)
			}
		})
	}
}

func TestParameterLimitPlanLiteralBounds(t *testing.T) {
	for _, limit := range []int64{0, 2, 1<<63 - 1, -1} {
		member := parameterLimitMember()
		member.Plans = []declaration.Plan{{ID: "read", Statements: []declaration.PlanStatement{{
			ID: "read", Query: declaration.Ref{Symbol: "list"}, Cardinality: declaration.CardinalityMany,
			Bindings: []declaration.PlanBinding{
				{Parameter: "a-limit", Value: declaration.Int64(limit)},
				{Parameter: "z-after", Value: declaration.Int64(0)},
			},
		}}}}
		model, err := member.Normalize()
		if limit < 0 {
			if !errors.Is(err, declaration.ErrInvalidSchema) {
				t.Fatalf("negative plan literal: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		artifacts, err := compiler.CompilePlans([]compiler.SchemaMember{{MemberID: "pages.member/v1", Resource: "database.primary", Model: model}})
		if err != nil || len(artifacts) != 1 || artifacts[0].Plan.Statements[0].Args[0].Int64 != limit {
			t.Fatalf("literal bound %d: %#v, %v", limit, artifacts, err)
		}
	}
}

func TestParameterLimitImportedPlanLiteralBounds(t *testing.T) {
	for _, limit := range []int64{0, 2, -1} {
		member := parameterLimitMember()
		model, err := member.Normalize()
		if err != nil {
			t.Fatal(err)
		}
		owner := compiler.SchemaMember{MemberID: "consumer.member/v1", Resource: "database.primary", Model: declaration.Model{
			Namespace: "consumer", Imports: []string{"pages.member/v1"},
			Plans: []declaration.Plan{{ID: "read", Statements: []declaration.PlanStatement{{
				ID: "read", Query: declaration.Ref{Member: "pages.member/v1", Symbol: "list"}, Cardinality: declaration.CardinalityMany,
				Bindings: []declaration.PlanBinding{{Parameter: "a-limit", Value: declaration.Int64(limit)}, {Parameter: "z-after", Value: declaration.Int64(0)}},
			}}}},
		}}
		artifacts, err := compiler.CompilePlans([]compiler.SchemaMember{owner, {MemberID: "pages.member/v1", Resource: "database.primary", Model: model}})
		if limit < 0 {
			if !errors.Is(err, compiler.ErrPlanCompilation) || len(artifacts) != 0 {
				t.Fatalf("negative imported limit returned artifacts: %#v, %v", artifacts, err)
			}
			continue
		}
		if err != nil || len(artifacts) != 1 || artifacts[0].Plan.Statements[0].Args[0].Int64 != limit {
			t.Fatalf("imported limit %d: %#v, %v", limit, artifacts, err)
		}
	}
}

func TestCompileQueriesParameterLimitGroupedJoin(t *testing.T) {
	member := parameterLimitMember()
	member.Tables = append(member.Tables, declaration.Table{ID: "tags", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}}})
	query := &member.Queries[0]
	tags := declaration.Ref{Symbol: "tags"}
	query.Joins = []declaration.Join{{Kind: declaration.JoinLeft, Table: tags, On: declaration.JoinCondition{
		Left: declaration.ColumnRef{Table: query.Table, Column: "id"}, Right: declaration.ColumnRef{Table: tags, Column: "id"},
	}}}
	query.Projection = []declaration.Projection{{Table: tags, Column: "id", Alias: "key"}, {Aggregate: declaration.AggregateCount, Alias: "total"}}
	query.Results = []declaration.ResultField{{ID: "key", Source: "key", GoField: "Key", Type: declaration.TypeInt64, Nullable: true}, {ID: "total", Source: "total", GoField: "Total", Type: declaration.TypeInt64}}
	query.GroupBy = []declaration.ColumnRef{{Table: tags, Column: "id"}}
	query.Ordering = []declaration.Ordering{{Column: "key", Direction: declaration.OrderingAscending}}
	query.HasOffset, query.Offset = true, 1
	model, err := member.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{{MemberID: "pages.member/v1", Resource: "database.primary", Model: model}})
	if err != nil || len(artifacts) != 1 || !strings.Contains(artifacts[0].SQL, `GROUP BY "t1"."id" ORDER BY "t1"."id" ASC LIMIT $1 OFFSET 1;`) {
		t.Fatalf("joined group limit: %#v, %v", artifacts, err)
	}
}

func parameterLimitMember() declaration.Member[struct{}] {
	return declaration.Member[struct{}]{Namespace: "pages",
		Tables: []declaration.Table{{ID: "records", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}}}},
		Queries: []declaration.Query{{ID: "list", Method: "List", Cardinality: declaration.CardinalityMany,
			Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: "records"},
			Parameters:     []declaration.Parameter{{ID: "a-limit", GoField: "PageSize", Type: declaration.TypeInt64}, {ID: "z-after", GoField: "After", Type: declaration.TypeInt64}},
			Projection:     []declaration.Projection{{Column: "id"}},
			Results:        []declaration.ResultField{{ID: "id", Source: "id", GoField: "ID", Type: declaration.TypeInt64}},
			Predicate:      declaration.Predicate{Kind: declaration.PredicateGreater, Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Kind: declaration.TypeInt64, Set: true, Parameter: "z-after"}},
			Ordering:       []declaration.Ordering{{Column: "id", Direction: declaration.OrderingAscending}},
			LimitParameter: "a-limit",
		}},
	}
}
