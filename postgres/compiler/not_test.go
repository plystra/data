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

func negate(predicate declaration.Predicate) declaration.Predicate {
	return declaration.Predicate{Kind: declaration.PredicateNot, Items: []declaration.Predicate{predicate}}
}

func TestCompileQueriesNot(t *testing.T) {
	member := containsMember()
	query := &member.Model.Queries[0]
	query.Predicate = negate(query.Predicate)
	before, err := json.Marshal(member.Model)
	if err != nil {
		t.Fatal(err)
	}
	first, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || len(first) != 1 || !strings.Contains(first[0].SQL, `WHERE (NOT ((pg_catalog.strpos("path", $1) > 0)))`) {
		t.Fatalf("NOT intent was not lowered: %#v, %v", first, err)
	}
	second, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Fatal("NOT SQL changed on repetition", err)
	}
	after, err := json.Marshal(member.Model)
	if err != nil || string(after) != string(before) {
		t.Fatal("NOT compilation changed its input", err)
	}
	query.Predicate = query.Predicate.Items[0]
	positive, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || positive[0].Digest == first[0].Digest {
		t.Fatal("NOT intent did not bind the SQL digest", err)
	}
	query.Predicate = negate(negate(query.Predicate))
	double, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || !strings.Contains(double[0].SQL, `NOT ((NOT (`) {
		t.Fatalf("double negation: %#v, %v", double, err)
	}
	for _, kind := range []declaration.PredicateKind{declaration.PredicateAnd, declaration.PredicateOr} {
		query.Parameters = nil
		query.Predicate = negate(declaration.Predicate{Kind: kind, Items: []declaration.Predicate{
			{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Int64(1)},
			{Kind: declaration.PredicateIsNull, Left: declaration.ColumnRef{Column: "path"}},
		}})
		artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member})
		operator := strings.ToUpper(string(kind))
		if err != nil || !strings.Contains(artifacts[0].SQL, `WHERE (NOT (("id" = 1) `+operator+` ("path" IS NULL)))`) {
			t.Fatalf("negated %s: %#v, %v", kind, artifacts, err)
		}
	}
	for _, operation := range []declaration.OperationKind{declaration.OperationUpdate, declaration.OperationDelete} {
		query.Operation, query.Projection, query.Results = operation, nil, nil
		query.Assignments = nil
		if operation == declaration.OperationUpdate {
			query.Assignments = []declaration.Assignment{{Column: "path", Value: declaration.String("changed")}}
		}
		if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err != nil || !strings.Contains(artifacts[0].SQL, "WHERE (NOT (") {
			t.Fatalf("negated %s: %#v, %v", operation, artifacts, err)
		}
	}
}

func TestNotRejectsInvalidIntent(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*declaration.Predicate)
	}{
		{"no child", func(p *declaration.Predicate) { p.Items = nil }},
		{"empty items", func(p *declaration.Predicate) { p.Items = []declaration.Predicate{} }},
		{"two children", func(p *declaration.Predicate) { p.Items = append(p.Items, p.Items[0]) }},
		{"empty child", func(p *declaration.Predicate) { p.Items[0] = declaration.Predicate{} }},
		{"left operand", func(p *declaration.Predicate) { p.Left.Column = "path" }},
		{"right operand", func(p *declaration.Predicate) { p.Right.Column = "path" }},
		{"ignored value", func(p *declaration.Predicate) { p.Value.Kind = declaration.TypeString }},
		{"unknown child", func(p *declaration.Predicate) { p.Items[0].Kind = "raw-sql" }},
		{"wrong column type", func(p *declaration.Predicate) { p.Items[0].Left.Column = "id" }},
		{"missing parameter", func(p *declaration.Predicate) { p.Items[0].Value.Parameter = "missing" }},
		{"unknown table", func(p *declaration.Predicate) { p.Items[0].Left.Table.Symbol = "missing" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			member := containsMember()
			member.Model.Queries[0].Predicate = negate(member.Model.Queries[0].Predicate)
			test.edit(&member.Model.Queries[0].Predicate)
			artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member})
			if !errors.Is(err, compiler.ErrQueryCompilation) || len(artifacts) != 0 {
				t.Fatalf("invalid NOT emitted: %#v, %v", artifacts, err)
			}
		})
	}
}

func TestNotTextLiteralsAndContextBoundaries(t *testing.T) {
	for _, kind := range []declaration.PredicateKind{declaration.PredicateStartsWith, declaration.PredicateContains, declaration.PredicateEndsWith} {
		member := containsMember()
		query := &member.Model.Queries[0]
		query.Parameters = nil
		query.Predicate.Kind = kind
		query.Predicate.Value = declaration.String("100%_\\'界")
		query.Predicate = negate(query.Predicate)
		if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err != nil || len(artifacts) != 1 || !strings.Contains(artifacts[0].SQL, "WHERE (NOT (") || !strings.Contains(artifacts[0].SQL, "100%_\\''界") {
			t.Fatalf("negated literal %s: %#v, %v", kind, artifacts, err)
		}
	}
	for _, nested := range []bool{false, true} {
		check := notMemberForCheck()
		predicate := negate(declaration.Predicate{Kind: declaration.PredicateIsNull, Left: declaration.ColumnRef{Column: "path"}})
		if nested {
			predicate = declaration.Predicate{Kind: declaration.PredicateAnd, Items: []declaration.Predicate{predicate, {Kind: declaration.PredicateIsNotNull, Left: declaration.ColumnRef{Column: "path"}}}}
		}
		check.Tables[0].Constraints = []declaration.Constraint{{ID: "check", Kind: declaration.ConstraintCheck, Check: predicate}}
		if _, err := check.Normalize(); !errors.Is(err, declaration.ErrUnsupported) {
			t.Fatalf("NOT CHECK accepted: %v", err)
		}
		member := ungroupedHavingMember()
		query := &member.Model.Queries[0]
		query.Having = negate(query.Having)
		if nested {
			query.Having = declaration.Predicate{Kind: declaration.PredicateAnd, Items: []declaration.Predicate{query.Having, query.Having}}
		}
		if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); !errors.Is(err, compiler.ErrQueryCompilation) || len(artifacts) != 0 || !strings.Contains(err.Error(), `having predicate "not"`) {
			t.Fatalf("NOT HAVING accepted: %#v, %v", artifacts, err)
		}
	}
}

func notMemberForCheck() declaration.Member[declaration.NoAccess] {
	member := containsMember()
	return declaration.Member[declaration.NoAccess]{Namespace: member.Model.Namespace, Tables: member.Model.Tables}
}
