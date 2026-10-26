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

func TestCompileQueriesTextContains(t *testing.T) {
	member := containsMember()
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
		t.Fatalf("nondeterministic substring: %#v, %v", second, err)
	}
	if len(first) != 1 || !strings.Contains(first[0].SQL, `WHERE (pg_catalog.strpos("path", $1) > 0)`) {
		t.Fatalf("contains SQL: %#v", first)
	}
	after, err := json.Marshal(member.Model)
	if err != nil || string(before) != string(after) {
		t.Fatalf("compilation mutated input: %v", err)
	}
	member.Model.Queries[0].Parameters = nil
	member.Model.Queries[0].Predicate.Value = declaration.String("100%_\\'界")
	literal, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || len(literal) != 1 || !strings.Contains(literal[0].SQL, `(pg_catalog.strpos("path", '100%_\''界') > 0)`) {
		t.Fatalf("literal contains SQL: %#v, %v", literal, err)
	}
	if literal[0].Digest == first[0].Digest {
		t.Fatal("substring value did not bind SQL digest")
	}
	member.Model.Queries[0].Predicate.Value = declaration.String("")
	empty, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || len(empty) != 1 || !strings.Contains(empty[0].SQL, `(pg_catalog.strpos("path", '') > 0)`) {
		t.Fatalf("empty literal was not retained: %#v, %v", empty, err)
	}
	member.Model.Queries[0].Predicate.Kind = declaration.PredicateEqual
	equality, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || equality[0].Digest == empty[0].Digest {
		t.Fatalf("substring kind did not bind digest: %v", err)
	}
	for _, operation := range []declaration.OperationKind{declaration.OperationUpdate, declaration.OperationDelete} {
		member := containsMember()
		query := &member.Model.Queries[0]
		query.Operation, query.Projection, query.Results = operation, nil, nil
		if operation == declaration.OperationUpdate {
			query.Assignments = []declaration.Assignment{{Column: "path", Value: declaration.String("renamed")}}
		}
		artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member})
		if err != nil || len(artifacts) != 1 || !strings.Contains(artifacts[0].SQL, `WHERE (pg_catalog.strpos("path", $1) > 0)`) {
			t.Fatalf("%s substring: %#v, %v", operation, artifacts, err)
		}
	}
}

func TestTextContainsRejectsInvalidIntent(t *testing.T) {
	rejectInvalidTextPredicate(t, declaration.PredicateContains)
}

func rejectInvalidTextPredicate(t *testing.T, kind declaration.PredicateKind) {
	t.Helper()
	for _, test := range []struct {
		name   string
		change func(*declaration.Query)
	}{
		{"missing value", func(q *declaration.Query) { q.Predicate.Value = declaration.Value{} }},
		{"numeric value", func(q *declaration.Query) { q.Predicate.Value = declaration.Int64(1) }},
		{"missing parameter", func(q *declaration.Query) { q.Predicate.Value.Parameter = "missing" }},
		{"mixed value", func(q *declaration.Query) { q.Predicate.Value.String = "ignored" }},
		{"right column", func(q *declaration.Query) { q.Predicate.Right.Column = "path" }},
		{"nested items", func(q *declaration.Query) { q.Predicate.Items = []declaration.Predicate{} }},
		{"absent column", func(q *declaration.Query) { q.Predicate.Left.Column = "missing" }},
		{"numeric column", func(q *declaration.Query) { q.Predicate.Left.Column = "id" }},
		{"unintroduced table", func(q *declaration.Query) { q.Predicate.Left.Table.Symbol = "missing" }},
		{"NUL literal", func(q *declaration.Query) { q.Predicate.Value = declaration.String("\x00") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			member := containsMember()
			member.Model.Queries[0].Predicate.Kind = kind
			test.change(&member.Model.Queries[0])
			artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member})
			if !errors.Is(err, compiler.ErrQueryCompilation) || len(artifacts) != 0 {
				t.Fatalf("invalid %s emitted: %#v, %v", kind, artifacts, err)
			}
		})
	}
}

func TestTextContainsRejectsCheckAndHaving(t *testing.T) {
	rejectTextPredicateCheckAndHaving(t, declaration.PredicateContains)
}

func rejectTextPredicateCheckAndHaving(t *testing.T, kind declaration.PredicateKind) {
	t.Helper()
	member := containsMember()
	predicate := member.Model.Queries[0].Predicate
	predicate.Kind = kind
	predicate.Value = declaration.String("/")
	check := declaration.Member[declaration.NoAccess]{Namespace: member.Model.Namespace, Tables: containsMember().Model.Tables}
	check.Tables[0].Constraints = []declaration.Constraint{{ID: "needle", Kind: declaration.ConstraintCheck, Check: declaration.Predicate{
		Kind: declaration.PredicateAnd, Items: []declaration.Predicate{predicate, {Kind: declaration.PredicateIsNotNull, Left: declaration.ColumnRef{Column: "path"}}},
	}}}
	if _, err := check.Normalize(); !errors.Is(err, declaration.ErrUnsupported) {
		t.Fatalf("CHECK needle accepted: %v", err)
	}
	query := &member.Model.Queries[0]
	query.Parameters, query.Predicate = nil, declaration.Predicate{}
	query.Projection = append(query.Projection, declaration.Projection{Aggregate: declaration.AggregateCount, Alias: "total"})
	query.Results = append(query.Results, declaration.ResultField{ID: "total", Source: "total", Type: declaration.TypeInt64})
	query.GroupBy = []declaration.ColumnRef{{Column: "path"}}
	if _, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err != nil {
		t.Fatalf("grouped control: %v", err)
	}
	query.Having = predicate
	if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err == nil || len(artifacts) != 0 {
		t.Fatalf("HAVING needle accepted: %#v, %v", artifacts, err)
	}
}

func containsMember() compiler.SchemaMember {
	return compiler.SchemaMember{MemberID: "contains.member/v1", Resource: "database.primary", Model: declaration.Model{
		Namespace: "texts", Tables: []declaration.Table{{ID: "nodes", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}, {ID: "path", Type: declaration.TypeString, Nullable: true}}}},
		Queries: []declaration.Query{{ID: "list", Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: "nodes"},
			Parameters: []declaration.Parameter{{ID: "needle", Type: declaration.TypeString}},
			Projection: []declaration.Projection{{Column: "path"}}, Results: []declaration.ResultField{{ID: "path", Source: "path", Type: declaration.TypeString, Nullable: true}},
			Predicate: declaration.Predicate{Kind: declaration.PredicateContains, Left: declaration.ColumnRef{Column: "path"}, Value: declaration.Value{Kind: declaration.TypeString, Set: true, Parameter: "needle"}},
		}},
	}}
}
