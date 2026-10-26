package compiler_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestCompileQueriesDistinct(t *testing.T) {
	member := distinctMember()
	before, err := json.Marshal(member.Model)
	if err != nil {
		t.Fatal(err)
	}
	first, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil {
		t.Fatal(err)
	}
	second, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Fatalf("DISTINCT changed on repetition: %#v, %v", second, err)
	}
	if len(first) != 1 || !strings.Contains(first[0].SQL, `SELECT DISTINCT "path" AS "label" FROM "prefixes"."nodes" ORDER BY "path" ASC LIMIT 2 OFFSET 1;`) {
		t.Fatalf("DISTINCT SQL: %#v", first)
	}
	after, err := json.Marshal(member.Model)
	if err != nil || string(before) != string(after) {
		t.Fatalf("DISTINCT mutated input: %v", err)
	}
	logical := declaration.Member[declaration.NoAccess]{Namespace: member.Model.Namespace, Tables: member.Model.Tables, Queries: member.Model.Queries}
	distinctDigest, err := logical.Digest()
	if err != nil {
		t.Fatal(err)
	}
	logical.Queries[0].Distinct = false
	member.Model.Queries[0].Distinct = false
	plainDigest, err := logical.Digest()
	if err != nil || plainDigest == distinctDigest {
		t.Fatalf("DISTINCT is absent from logical digest: %v", err)
	}
	plain, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || plain[0].SQL != strings.Replace(first[0].SQL, "SELECT DISTINCT ", "SELECT ", 1) || plain[0].Digest == first[0].Digest {
		t.Fatalf("plain SQL changed: %#v, %v", plain, err)
	}
	encoded, err := json.Marshal(logical.Queries[0])
	if err != nil || strings.Contains(string(encoded), `"distinct"`) {
		t.Fatalf("false DISTINCT changed JSON: %s, %v", encoded, err)
	}
	var decoded declaration.Query
	encoded, err = json.Marshal(distinctMember().Model.Queries[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil || !decoded.Distinct {
		t.Fatalf("DISTINCT JSON round trip failed: %v", err)
	}
}

func TestDistinctOrderingUsesProjectedSources(t *testing.T) {
	member := distinctMember()
	query := &member.Model.Queries[0]
	query.Projection = append(query.Projection, declaration.Projection{Column: "id", Alias: "path"})
	query.Results = append(query.Results, declaration.ResultField{ID: "id", Source: "path", Type: declaration.TypeInt64})
	artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || !strings.Contains(artifacts[0].SQL, `ORDER BY "nodes"."path" ASC`) {
		t.Fatalf("shadowed DISTINCT ordering: %#v, %v", artifacts, err)
	}
	query.Projection[0].Table = query.Table
	query.Ordering[0].Table = query.Table
	if _, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err != nil {
		t.Fatalf("explicit base reference: %v", err)
	}
	query.Ordering[0].Column = "label"
	if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err == nil || len(artifacts) != 0 {
		t.Fatalf("output alias used as source: %#v, %v", artifacts, err)
	}
}

func TestDistinctRejectsMutationAndUnprojectedOrdering(t *testing.T) {
	member := distinctMember()
	member.Model.Queries[0].Ordering[0].Column = "id"
	if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err == nil || len(artifacts) != 0 {
		t.Fatalf("unprojected DISTINCT ordering: %#v, %v", artifacts, err)
	}
	for _, operation := range []declaration.OperationKind{declaration.OperationInsert, declaration.OperationUpdate, declaration.OperationDelete} {
		member := distinctMember()
		query := &member.Model.Queries[0]
		query.Operation, query.Distinct = operation, false
		query.Projection, query.Results, query.Ordering = nil, nil, nil
		query.HasLimit, query.Limit, query.HasOffset, query.Offset = false, 0, false, 0
		if operation != declaration.OperationDelete {
			query.Assignments = []declaration.Assignment{{Column: "path", Value: declaration.String("set")}}
		}
		if operation != declaration.OperationInsert {
			query.Predicate = declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Int64(1)}
		}
		if _, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err != nil {
			t.Fatalf("valid %s control: %v", operation, err)
		}
		query.Distinct = true
		if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); !errors.Is(err, compiler.ErrQueryCompilation) || len(artifacts) != 0 {
			t.Fatalf("DISTINCT %s accepted: %#v, %v", operation, artifacts, err)
		}
	}
}

func TestDistinctComposesWithStarAndAggregates(t *testing.T) {
	member := distinctMember()
	query := &member.Model.Queries[0]
	query.Projection, query.Results = nil, nil
	if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err != nil || !strings.Contains(artifacts[0].SQL, "SELECT DISTINCT * FROM") {
		t.Fatalf("logical DISTINCT star: %#v, %v", artifacts, err)
	}
	member = distinctMember()
	query = &member.Model.Queries[0]
	query.Projection = append(query.Projection, declaration.Projection{Aggregate: declaration.AggregateCount, Alias: "total"})
	query.Results = append(query.Results, declaration.ResultField{ID: "total", Source: "total", Type: declaration.TypeInt64})
	query.GroupBy = []declaration.ColumnRef{{Column: "path"}}
	query.Ordering[0].Column = "label"
	if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err != nil || !strings.Contains(artifacts[0].SQL, `SELECT DISTINCT "path" AS "label", COUNT(*) AS "total"`) {
		t.Fatalf("grouped DISTINCT: %#v, %v", artifacts, err)
	}
	query.GroupBy, query.Ordering = nil, nil
	query.HasLimit, query.Limit, query.HasOffset, query.Offset = false, 0, false, 0
	query.Projection, query.Results = query.Projection[1:], query.Results[1:]
	if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err != nil || !strings.Contains(artifacts[0].SQL, `SELECT DISTINCT COUNT(*) AS "total"`) {
		t.Fatalf("aggregate DISTINCT: %#v, %v", artifacts, err)
	}
}

func TestDistinctStarRejectsJoinedOrdering(t *testing.T) {
	member := distinctMember()
	member.Model.Tables = append(member.Model.Tables, declaration.Table{ID: "links", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}, {ID: "path", Type: declaration.TypeString}}})
	query := &member.Model.Queries[0]
	query.Projection, query.Results = nil, nil
	query.Joins = []declaration.Join{{Kind: declaration.JoinInner, Table: declaration.Ref{Symbol: "links"}, On: declaration.JoinCondition{
		Left: declaration.ColumnRef{Table: query.Table, Column: "id"}, Right: declaration.ColumnRef{Table: declaration.Ref{Symbol: "links"}, Column: "id"},
	}}}
	query.Ordering[0] = declaration.Ordering{Table: declaration.Ref{Symbol: "links"}, Column: "path", Direction: declaration.OrderingAscending}
	if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err == nil || len(artifacts) != 0 {
		t.Fatalf("unprojected joined star ordering accepted: %#v, %v", artifacts, err)
	}
	query.Distinct = false
	if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err != nil || !strings.Contains(artifacts[0].SQL, `ORDER BY "t1"."path" ASC`) {
		t.Fatalf("ordinary joined star ordering changed: %#v, %v", artifacts, err)
	}
	query.Distinct = true
	for _, table := range []declaration.Ref{{}, query.Table} {
		query.Ordering[0] = declaration.Ordering{Table: table, Column: "id", Direction: declaration.OrderingAscending}
		if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err != nil || !strings.Contains(artifacts[0].SQL, `SELECT DISTINCT "t0".* FROM`) || !strings.Contains(artifacts[0].SQL, `ORDER BY "t0"."id" ASC`) {
			t.Fatalf("projected base star ordering rejected: %#v, %v", artifacts, err)
		}
	}
}

func distinctMember() compiler.SchemaMember {
	member := prefixMember()
	query := &member.Model.Queries[0]
	query.Distinct, query.Parameters, query.Predicate = true, nil, declaration.Predicate{}
	query.Projection[0].Alias, query.Results[0].Source = "label", "label"
	query.Ordering = []declaration.Ordering{{Column: "path", Direction: declaration.OrderingAscending}}
	query.HasLimit, query.Limit, query.HasOffset, query.Offset = true, 2, true, 1
	return member
}
