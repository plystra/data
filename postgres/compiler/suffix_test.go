package compiler_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestCompileQueriesTextSuffix(t *testing.T) {
	member := containsMember()
	member.Model.Queries[0].Predicate.Kind = declaration.PredicateEndsWith
	before, err := json.Marshal(member.Model)
	if err != nil {
		t.Fatal(err)
	}
	artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || len(artifacts) != 1 || !strings.Contains(artifacts[0].SQL, `WHERE (pg_catalog.right("path", pg_catalog.length($1)) = $1)`) {
		t.Fatalf("suffix intent was not lowered: %#v, %v", artifacts, err)
	}
	repeated, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || !reflect.DeepEqual(artifacts, repeated) {
		t.Fatal("suffix SQL changed on repetition", err)
	}
	after, err := json.Marshal(member.Model)
	if err != nil || string(before) != string(after) {
		t.Fatal("suffix compilation changed its input", err)
	}
	query := &member.Model.Queries[0]
	query.Parameters = nil
	for _, test := range []struct{ value, sql string }{
		{"", `(pg_catalog.right("path", pg_catalog.length('')) = '')`},
		{"end", `(pg_catalog.right("path", pg_catalog.length('end')) = 'end')`},
		{"100%_\\'界", `(pg_catalog.right("path", pg_catalog.length('100%_\''界')) = '100%_\''界')`},
	} {
		query.Predicate.Value = declaration.String(test.value)
		literal, err := compiler.CompileQueries([]compiler.SchemaMember{member})
		if err != nil || len(literal) != 1 || !strings.Contains(literal[0].SQL, test.sql) || literal[0].Digest == artifacts[0].Digest {
			t.Fatalf("suffix literal = %#v, %v", literal, err)
		}
		query.Predicate.Kind = declaration.PredicateContains
		contains, err := compiler.CompileQueries([]compiler.SchemaMember{member})
		if err != nil || contains[0].Digest == literal[0].Digest {
			t.Fatal("different text-match intent shared a SQL digest", err)
		}
		query.Predicate.Kind = declaration.PredicateEndsWith
	}
	for _, operation := range []declaration.OperationKind{declaration.OperationUpdate, declaration.OperationDelete} {
		query.Operation, query.Projection, query.Results = operation, nil, nil
		query.Assignments = nil
		if operation == declaration.OperationUpdate {
			query.Assignments = []declaration.Assignment{{Column: "path", Value: declaration.String("renamed")}}
		}
		mutations, err := compiler.CompileQueries([]compiler.SchemaMember{member})
		if err != nil || len(mutations) != 1 || !strings.Contains(mutations[0].SQL, "WHERE (pg_catalog.right(") {
			t.Fatalf("%s suffix = %#v, %v", operation, mutations, err)
		}
	}
}

func TestTextSuffixRejectsInvalidIntent(t *testing.T) {
	rejectInvalidTextPredicate(t, declaration.PredicateEndsWith)
}

func TestTextSuffixRejectsCheckAndHaving(t *testing.T) {
	rejectTextPredicateCheckAndHaving(t, declaration.PredicateEndsWith)
}
