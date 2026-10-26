package compiler_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestCompileQueriesParameterOffset(t *testing.T) {
	member := parameterLimitMember()
	model, err := member.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(model)
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.Replace(raw, []byte(`"limit_parameter":"a-limit"`), []byte(`"limit_parameter":"a-limit","offset_parameter":"z-after"`), 1)
	if err := json.Unmarshal(raw, &model); err != nil {
		t.Fatal(err)
	}
	artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{{MemberID: "pages.member/v1", Resource: "database.primary", Model: model}})
	if err != nil || len(artifacts) != 1 || !strings.Contains(artifacts[0].SQL, `LIMIT $1 OFFSET $2;`) {
		t.Fatalf("parameter offset was not lowered: %#v, %v", artifacts, err)
	}
}

func parameterOffsetMember() declaration.Member[struct{}] {
	member := parameterLimitMember()
	query := &member.Queries[0]
	query.Parameters[0].ID, query.Parameters[0].GoField = "a-skip", "Skip"
	query.LimitParameter, query.OffsetParameter = "", "a-skip"
	return member
}

func TestParameterOffsetDeterminismAndLiteralControl(t *testing.T) {
	member := parameterOffsetMember()
	before, err := member.Digest()
	if err != nil {
		t.Fatal(err)
	}
	compile := func() []compiler.QueryArtifact {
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
	first := compile()
	if !strings.Contains(first[0].SQL, `WHERE "id" > $2 ORDER BY "id" ASC OFFSET $1;`) {
		t.Fatal(first[0].SQL)
	}
	member.Queries[0].Parameters[0], member.Queries[0].Parameters[1] = member.Queries[0].Parameters[1], member.Queries[0].Parameters[0]
	if !reflect.DeepEqual(first, compile()) {
		t.Fatal("authored parameter order changed offset SQL")
	}
	if after, err := member.Digest(); err != nil || after != before {
		t.Fatal("compilation changed offset intent", err)
	}
	query := &member.Queries[0]
	query.HasLimit, query.Limit = true, 2
	if sql := compile()[0].SQL; !strings.Contains(sql, `LIMIT 2 OFFSET $1;`) {
		t.Fatal(sql)
	}
	query.HasLimit, query.Limit, query.LimitParameter = false, 0, "a-skip"
	if sql := compile()[0].SQL; !strings.Contains(sql, `LIMIT $1 OFFSET $1;`) {
		t.Fatal(sql)
	}
	query.LimitParameter, query.OffsetParameter = "", ""
	query.HasOffset, query.Offset = true, 1
	query.Parameters = query.Parameters[:1]
	if sql := compile()[0].SQL; !strings.Contains(sql, `WHERE "id" > $1 ORDER BY "id" ASC OFFSET 1;`) {
		t.Fatal(sql)
	}
	raw, err := json.Marshal(query)
	if err != nil || bytes.Contains(raw, []byte("offset_parameter")) {
		t.Fatal("absent offset changed query JSON", err)
	}
}

func TestParameterOffsetRejectsInvalidDeclarations(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*declaration.Query)
	}{
		{"missing parameter", func(q *declaration.Query) { q.OffsetParameter = "missing" }},
		{"unsigned parameter", func(q *declaration.Query) { q.Parameters[0].Type = declaration.TypeUint64 }},
		{"string parameter", func(q *declaration.Query) { q.Parameters[0].Type = declaration.TypeString }},
		{"literal zero", func(q *declaration.Query) { q.HasOffset = true }},
		{"literal value", func(q *declaration.Query) { q.Offset = 1 }},
		{"insert", func(q *declaration.Query) {
			q.Operation, q.Method, q.Cardinality = declaration.OperationInsert, "", ""
			q.Projection, q.Results, q.Ordering = nil, nil, nil
			q.Predicate = declaration.Predicate{}
			q.Assignments = []declaration.Assignment{{Column: "id", Value: declaration.Int64(1)}}
		}},
		{"update", func(q *declaration.Query) {
			q.Operation, q.Method, q.Cardinality = declaration.OperationUpdate, "", ""
			q.Projection, q.Results, q.Ordering = nil, nil, nil
			q.Assignments = []declaration.Assignment{{Column: "id", Value: declaration.Int64(1)}}
		}},
		{"delete", func(q *declaration.Query) {
			q.Operation, q.Method, q.Cardinality = declaration.OperationDelete, "", ""
			q.Projection, q.Results, q.Ordering = nil, nil, nil
		}},
		{"ungrouped aggregate", func(q *declaration.Query) {
			q.Projection = []declaration.Projection{{Aggregate: declaration.AggregateCount, Alias: "total"}}
			q.Results = []declaration.ResultField{{ID: "total", Source: "total", GoField: "Total", Type: declaration.TypeInt64}}
			q.Ordering = nil
		}},
		{"unordered group", func(q *declaration.Query) {
			q.GroupBy = []declaration.ColumnRef{{Column: "id"}}
			q.Projection = append(q.Projection, declaration.Projection{Aggregate: declaration.AggregateCount, Alias: "total"})
			q.Results = append(q.Results, declaration.ResultField{ID: "total", Source: "total", GoField: "Total", Type: declaration.TypeInt64})
			q.Ordering = []declaration.Ordering{{Column: "total", Direction: declaration.OrderingDescending}}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			member := parameterOffsetMember()
			test.edit(&member.Queries[0])
			if _, err := member.Normalize(); err == nil {
				t.Fatal("invalid offset normalized")
			}
			artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{{MemberID: "pages.member/v1", Resource: "database.primary", Model: declaration.Model{Namespace: member.Namespace, Tables: member.Tables, Queries: member.Queries}}})
			if !errors.Is(err, compiler.ErrQueryCompilation) || len(artifacts) != 0 {
				t.Fatalf("invalid offset emitted: %#v, %v", artifacts, err)
			}
		})
	}
}

func TestParameterOffsetPlanLiteralBounds(t *testing.T) {
	for _, offset := range []int64{0, 2, 1<<63 - 1, -1} {
		for _, imported := range []bool{false, true} {
			member := parameterOffsetMember()
			model, err := member.Normalize()
			if err != nil {
				t.Fatal(err)
			}
			ref := declaration.Ref{Symbol: "list"}
			owner := compiler.SchemaMember{MemberID: "pages.member/v1", Resource: "database.primary", Model: model}
			members := []compiler.SchemaMember{}
			if imported {
				ref.Member = "pages.member/v1"
				members = append(members, owner)
				owner.MemberID = "consumer.member/v1"
				owner.Model = declaration.Model{Namespace: "consumer", Imports: []string{"pages.member/v1"}}
			}
			owner.Model.Plans = []declaration.Plan{{ID: "read", Statements: []declaration.PlanStatement{{ID: "read", Query: ref, Cardinality: declaration.CardinalityMany, Bindings: []declaration.PlanBinding{{Parameter: "a-skip", Value: declaration.Int64(offset)}, {Parameter: "z-after", Value: declaration.Int64(0)}}}}}}
			members = append(members, owner)
			artifacts, err := compiler.CompilePlans(members)
			if offset < 0 {
				if !errors.Is(err, compiler.ErrPlanCompilation) || len(artifacts) != 0 {
					t.Fatalf("negative offset imported=%t: %#v, %v", imported, artifacts, err)
				}
				continue
			}
			if err != nil || len(artifacts) != 1 || artifacts[0].Plan.Statements[0].Args[0].Int64 != offset {
				t.Fatalf("offset %d imported=%t: %#v, %v", offset, imported, artifacts, err)
			}
		}
	}
}

func TestCompileQueriesParameterOffsetGroupedJoin(t *testing.T) {
	member := parameterOffsetMember()
	member.Tables = append(member.Tables, declaration.Table{ID: "tags", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}}})
	query := &member.Queries[0]
	tags := declaration.Ref{Symbol: "tags"}
	query.Joins = []declaration.Join{{Kind: declaration.JoinLeft, Table: tags, On: declaration.JoinCondition{Left: declaration.ColumnRef{Table: query.Table, Column: "id"}, Right: declaration.ColumnRef{Table: tags, Column: "id"}}}}
	query.Projection = []declaration.Projection{{Table: tags, Column: "id", Alias: "key"}, {Aggregate: declaration.AggregateCount, Alias: "total"}}
	query.Results = []declaration.ResultField{{ID: "key", Source: "key", GoField: "Key", Type: declaration.TypeInt64, Nullable: true}, {ID: "total", Source: "total", GoField: "Total", Type: declaration.TypeInt64}}
	query.GroupBy = []declaration.ColumnRef{{Table: tags, Column: "id"}}
	query.Ordering = []declaration.Ordering{{Column: "key", Direction: declaration.OrderingAscending}}
	query.HasLimit, query.Limit = true, 1
	model, err := member.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{{MemberID: "pages.member/v1", Resource: "database.primary", Model: model}})
	if err != nil || len(artifacts) != 1 || !strings.Contains(artifacts[0].SQL, `GROUP BY "t1"."id" ORDER BY "t1"."id" ASC LIMIT 1 OFFSET $1;`) {
		t.Fatalf("grouped offset: %#v, %v", artifacts, err)
	}
}
