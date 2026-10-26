package compiler_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestCompileQueriesExplicitNullAssignments(t *testing.T) {
	var assignments []declaration.Assignment
	if err := json.Unmarshal([]byte(`[{"column":"optional","set_null":true}]`), &assignments); err != nil {
		t.Fatal(err)
	}
	member := compiler.SchemaMember{MemberID: "nullable.records/v1", Resource: "database.primary", Model: declaration.Model{
		Namespace: "nullable", Tables: []declaration.Table{{ID: "records", Columns: []declaration.Column{
			{ID: "id", Type: declaration.TypeInt64}, {ID: "optional", Type: declaration.TypeString, Nullable: true, Default: declaration.String("default")},
		}}}, Queries: []declaration.Query{{ID: "clear", Operation: declaration.OperationUpdate, Table: declaration.Ref{Symbol: "records"}, Assignments: assignments,
			Predicate: declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Int64(1)},
		}},
	}}
	artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil || len(artifacts) != 1 || !strings.Contains(artifacts[0].SQL, `SET "optional" = NULL WHERE "id" = 1;`) {
		t.Fatalf("explicit NULL assignment: %#v, %v", artifacts, err)
	}
}

func TestNullAssignmentsTypesImportsAndOperations(t *testing.T) {
	for _, kind := range []declaration.ScalarType{declaration.TypeBool, declaration.TypeBytes, declaration.TypeFloat64, declaration.TypeInt64, declaration.TypeUint64, declaration.TypeString, declaration.TypeUUID, declaration.TypeTimestamp} {
		for _, operation := range []declaration.OperationKind{declaration.OperationInsert, declaration.OperationUpdate} {
			for _, imported := range []bool{false, true} {
				member := nullAssignmentMember()
				member.Model.Tables[0].Columns[1].Type = kind
				query := &member.Model.Queries[0]
				query.Operation = operation
				if operation == declaration.OperationInsert {
					query.Predicate = declaration.Predicate{}
				}
				members := []compiler.SchemaMember{member}
				if imported {
					catalog := member
					catalog.MemberID, catalog.Model.Namespace, catalog.Model.Queries = "catalog.records/v1", "catalog", nil
					members[0].Model.Tables = nil
					members[0].Model.Imports = []string{catalog.MemberID}
					members[0].Model.Queries[0].Table.Member = catalog.MemberID
					members = append(members, catalog)
				}
				before, _ := json.Marshal(members)
				first, err := compiler.CompileQueries(members)
				if err != nil || len(first) != 1 || !strings.Contains(first[0].SQL, "NULL") {
					t.Fatalf("%s %s imported=%t: %#v, %v", kind, operation, imported, first, err)
				}
				second, err := compiler.CompileQueries(members)
				after, _ := json.Marshal(members)
				if err != nil || !reflect.DeepEqual(first, second) || string(before) != string(after) {
					t.Fatalf("NULL compilation changed inputs or output: %v", err)
				}
				if imported {
					members[1].Model.Tables[0].Columns[1].Nullable = false
					if artifacts, err := compiler.CompileQueries(members); err == nil || len(artifacts) != 0 {
						t.Fatal("imported NOT NULL assignment returned artifacts")
					}
				}
			}
		}
	}
}

func TestNullAssignmentsRejectIgnoredAndRequiredValues(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*compiler.SchemaMember)
	}{
		{"required", func(m *compiler.SchemaMember) { m.Model.Tables[0].Columns[1].Nullable = false }},
		{"missing column", func(m *compiler.SchemaMember) { m.Model.Queries[0].Assignments[0].Column = "missing" }},
		{"value", func(m *compiler.SchemaMember) { m.Model.Queries[0].Assignments[0].Value = declaration.String("") }},
		{"unset value", func(m *compiler.SchemaMember) { m.Model.Queries[0].Assignments[0].Value.Parameter = "hidden" }},
		{"increment", func(m *compiler.SchemaMember) { m.Model.Queries[0].Assignments[0].Increment = true }},
		{"replacement", func(m *compiler.SchemaMember) {
			m.Model.Queries[0].Assignments[0].ReplacePrefix = declaration.PrefixReplacement{Prefix: declaration.String(""), With: declaration.String("")}
		}},
		{"select", func(m *compiler.SchemaMember) { m.Model.Queries[0].Operation = declaration.OperationSelect }},
		{"delete", func(m *compiler.SchemaMember) { m.Model.Queries[0].Operation = declaration.OperationDelete }},
	} {
		t.Run(test.name, func(t *testing.T) {
			member := nullAssignmentMember()
			test.edit(&member)
			if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err == nil || len(artifacts) != 0 {
				t.Fatalf("invalid NULL assignment returned artifacts: %#v, %v", artifacts, err)
			}
		})
	}
}

func TestNullAssignmentJSONAndDigest(t *testing.T) {
	member := nullAssignmentMember()
	root := declaration.Member[declaration.NoAccess]{Namespace: member.Model.Namespace, Tables: member.Model.Tables, Queries: member.Model.Queries}
	first, err := root.Digest()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(root.Queries[0].Assignments[0])
	if err != nil || string(encoded) != `{"column":"optional","value":{"kind":"","set":false},"set_null":true}` {
		t.Fatalf("NULL assignment JSON: %s, %v", encoded, err)
	}
	var restored declaration.Assignment
	if err := json.Unmarshal(encoded, &restored); err != nil || restored != root.Queries[0].Assignments[0] {
		t.Fatalf("NULL assignment roundtrip: %#v, %v", restored, err)
	}
	root.Queries[0].Assignments[0] = declaration.Assignment{Column: "optional", Value: declaration.String("")}
	second, err := root.Digest()
	if err != nil || first == second {
		t.Fatalf("NULL and empty text share a digest: %v", err)
	}
}

func nullAssignmentMember() compiler.SchemaMember {
	return compiler.SchemaMember{MemberID: "nullable.records/v1", Resource: "database.primary", Model: declaration.Model{
		Namespace: "nullable", Tables: []declaration.Table{{ID: "records", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}, {ID: "optional", Type: declaration.TypeString, Nullable: true}}}},
		Queries: []declaration.Query{{ID: "clear", Operation: declaration.OperationUpdate, Table: declaration.Ref{Symbol: "records"},
			Assignments: []declaration.Assignment{{Column: "optional", SetNull: true}},
			Predicate:   declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Int64(1)},
		}},
	}}
}
