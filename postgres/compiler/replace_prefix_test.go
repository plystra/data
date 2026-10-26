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

func TestCompileQueriesPrefixReplacement(t *testing.T) {
	for _, imported := range []bool{false, true} {
		members := []compiler.SchemaMember{prefixReplacementMember()}
		if imported {
			catalog := members[0]
			catalog.MemberID, catalog.Model.Namespace, catalog.Model.Queries = "catalog.member/v1", "catalog", nil
			members[0].Model.Tables = nil
			members[0].Model.Imports = []string{catalog.MemberID}
			members[0].Model.Queries[0].Table.Member = catalog.MemberID
			members = append(members, catalog)
		}
		before, err := json.Marshal(members)
		if err != nil {
			t.Fatal(err)
		}
		first, err := compiler.CompileQueries(members)
		if err != nil || len(first) != 1 {
			t.Fatalf("imported=%t: %#v: %v", imported, first, err)
		}
		want := `SET "path" = CASE WHEN pg_catalog.starts_with("path", $1) THEN $2 || pg_catalog.substr("path", pg_catalog.length($1) + 1) ELSE "path" END WHERE "id" = 1;`
		if !strings.Contains(first[0].SQL, want) {
			t.Fatalf("replacement SQL: %s", first[0].SQL)
		}
		second, err := compiler.CompileQueries(members)
		if err != nil || !reflect.DeepEqual(first, second) {
			t.Fatalf("replacement changed on repetition: %v", err)
		}
		after, err := json.Marshal(members)
		if err != nil || string(after) != string(before) {
			t.Fatalf("replacement mutated authored model: %v", err)
		}
		query := &members[0].Model.Queries[0]
		query.Parameters = nil
		query.Assignments[0].ReplacePrefix = declaration.PrefixReplacement{Prefix: declaration.String("\u754c/%_\\'"), With: declaration.String("")}
		literal, err := compiler.CompileQueries(members)
		if err != nil || literal[0].Digest == first[0].Digest || !strings.Contains(literal[0].SQL, `THEN '' || pg_catalog.substr(`) {
			t.Fatalf("literal replacement: %#v: %v", literal, err)
		}
		model := declaration.Member[declaration.NoAccess]{Namespace: members[0].Model.Namespace, Imports: members[0].Model.Imports, Tables: members[0].Model.Tables, Queries: members[0].Model.Queries}
		digest, err := model.Digest()
		if err != nil {
			t.Fatal(err)
		}
		model.Queries[0].Assignments[0].ReplacePrefix.With = declaration.String("changed")
		changed, err := model.Digest()
		if err != nil || changed == digest {
			t.Fatalf("replacement missing from logical digest: %v", err)
		}
	}
}

func TestPrefixReplacementRejectsInvalidAssignments(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*declaration.Query)
	}{
		{"missing prefix", func(q *declaration.Query) { q.Assignments[0].ReplacePrefix.Prefix = declaration.Value{} }},
		{"missing replacement", func(q *declaration.Query) { q.Assignments[0].ReplacePrefix.With = declaration.Value{} }},
		{"non-text operand", func(q *declaration.Query) { q.Assignments[0].ReplacePrefix.With = declaration.Int64(1) }},
		{"literal payload on parameter", func(q *declaration.Query) { q.Assignments[0].ReplacePrefix.Prefix.String = "ignored" }},
		{"unknown parameter", func(q *declaration.Query) { q.Assignments[0].ReplacePrefix.Prefix.Parameter = "missing" }},
		{"wrong parameter", func(q *declaration.Query) { q.Parameters[0].Type = declaration.TypeInt64 }},
		{"invalid literal", func(q *declaration.Query) { q.Assignments[0].ReplacePrefix.With = declaration.String("bad\x00text") }},
		{"mixed value", func(q *declaration.Query) { q.Assignments[0].Value = declaration.String("ignored") }},
		{"mixed increment", func(q *declaration.Query) { q.Assignments[0].Increment = true }},
		{"non-text target", func(q *declaration.Query) { q.Assignments[0].Column = "id" }},
		{"insert", func(q *declaration.Query) {
			q.Operation, q.Predicate = declaration.OperationInsert, declaration.Predicate{}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			member := prefixReplacementMember()
			test.edit(&member.Model.Queries[0])
			if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err == nil || len(artifacts) != 0 {
				t.Fatalf("invalid replacement accepted: %#v, %v", artifacts, err)
			}
		})
	}
}

func TestAssignmentWithoutPrefixReplacementPreservesJSON(t *testing.T) {
	for _, test := range []struct {
		assignment declaration.Assignment
		want       string
	}{
		{declaration.Assignment{Column: "path", Value: declaration.String("old")}, `{"column":"path","value":{"kind":"string","set":true,"string":"old"}}`},
		{declaration.Assignment{Column: "revision", Increment: true}, `{"column":"revision","value":{"kind":"","set":false},"increment":true}`},
	} {
		encoded, err := json.Marshal(test.assignment)
		if err != nil || string(encoded) != test.want {
			t.Fatalf("existing assignment JSON changed: %s: %v", encoded, err)
		}
	}
	assignment := prefixReplacementMember().Model.Queries[0].Assignments[0]
	encoded, err := json.Marshal(assignment)
	if err != nil {
		t.Fatal(err)
	}
	var decoded declaration.Assignment
	if err := json.Unmarshal(encoded, &decoded); err != nil || decoded != assignment {
		t.Fatalf("replacement JSON round trip: %#v: %v", decoded, err)
	}
}

func TestPrefixReplacementCountsTowardNodeLimit(t *testing.T) {
	member := prefixReplacementMember()
	query := &member.Model.Queries[0]
	assignment := query.Assignments[0]
	query.Assignments = make([]declaration.Assignment, declaration.MaximumNodes/2)
	for index := range query.Assignments {
		query.Assignments[index] = assignment
	}
	root := declaration.Member[declaration.NoAccess]{Namespace: member.Model.Namespace, Tables: member.Model.Tables, Queries: member.Model.Queries}
	if _, err := root.Normalize(); !errors.Is(err, declaration.ErrLimit) {
		t.Fatalf("prefix replacement bypassed node budget: %v", err)
	}
}

func prefixReplacementMember() compiler.SchemaMember {
	member := prefixMember()
	member.Model.Queries = []declaration.Query{{ID: "rewrite", Operation: declaration.OperationUpdate, Table: declaration.Ref{Symbol: "nodes"},
		Parameters: []declaration.Parameter{{ID: "with", Type: declaration.TypeString}, {ID: "prefix", Type: declaration.TypeString}},
		Assignments: []declaration.Assignment{{Column: "path", ReplacePrefix: declaration.PrefixReplacement{
			Prefix: declaration.Value{Kind: declaration.TypeString, Set: true, Parameter: "prefix"}, With: declaration.Value{Kind: declaration.TypeString, Set: true, Parameter: "with"},
		}}},
		Predicate: declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Int64(1)},
	}}
	return member
}
