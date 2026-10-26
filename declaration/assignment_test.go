package declaration_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/plystra/data/declaration"
)

func localAssignmentMember(column declaration.Column, assignment declaration.Assignment) declaration.Member[declaration.NoAccess] {
	column.ID = "value"
	return declaration.Member[declaration.NoAccess]{Namespace: "records",
		Tables: []declaration.Table{{ID: "entries", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}, column}}},
		Queries: []declaration.Query{{ID: "write", Operation: declaration.OperationUpdate, Table: declaration.Ref{Symbol: "entries"},
			Assignments: []declaration.Assignment{assignment},
			Predicate:   declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Int64(1)},
		}},
	}
}

func TestNormalizeRejectsMissingLocalAssignmentColumns(t *testing.T) {
	for _, assignment := range []declaration.Assignment{
		{Column: "missing", Value: declaration.String("")},
		{Column: "missing", SetNull: true},
		{Column: "missing", Increment: true},
		{Column: "missing", ReplacePrefix: declaration.PrefixReplacement{Prefix: declaration.String(""), With: declaration.String("new")}},
	} {
		member := localAssignmentMember(declaration.Column{Type: declaration.TypeString, Nullable: true}, assignment)
		for _, operation := range []declaration.OperationKind{declaration.OperationUpdate, declaration.OperationInsert} {
			if operation == declaration.OperationInsert && (assignment.Increment || assignment.ReplacePrefix != (declaration.PrefixReplacement{})) {
				continue
			}
			member.Queries[0].Operation = operation
			if operation == declaration.OperationInsert {
				member.Queries[0].Predicate = declaration.Predicate{}
			}
			model, err := member.Normalize()
			if !errors.Is(err, declaration.ErrReference) || !reflect.DeepEqual(model, declaration.Model{}) {
				t.Fatalf("missing %s assignment target accepted: %v", operation, err)
			}
			if digest, err := member.Digest(); !errors.Is(err, declaration.ErrReference) || digest != "" {
				t.Fatalf("invalid assignment acquired a digest: %q, %v", digest, err)
			}
		}
	}
}

func TestNormalizeValidatesLocalAssignmentScalarTypes(t *testing.T) {
	for _, value := range []declaration.Value{
		declaration.Bool(false), declaration.Bytes(""), declaration.Float64(0), declaration.Int64(0), declaration.Uint64(0),
		declaration.String(""), declaration.UUID("00000000-0000-0000-0000-000000000000"), declaration.Timestamp("0001-01-01T00:00:00Z"),
	} {
		t.Run(string(value.Kind), func(t *testing.T) {
			for _, operation := range []declaration.OperationKind{declaration.OperationInsert, declaration.OperationUpdate} {
				for _, nullable := range []bool{false, true} {
					for _, parameterized := range []bool{false, true} {
						member := localAssignmentMember(declaration.Column{Type: value.Kind, Nullable: nullable}, declaration.Assignment{Column: "value", Value: value})
						query := &member.Queries[0]
						query.Operation = operation
						if operation == declaration.OperationInsert {
							query.Predicate = declaration.Predicate{}
						}
						if parameterized {
							query.Parameters = []declaration.Parameter{{ID: "incoming", Type: value.Kind}}
							query.Assignments[0].Value = declaration.Value{Kind: value.Kind, Set: true, Parameter: "incoming"}
						}
						before, err := json.Marshal(member)
						if err != nil {
							t.Fatal(err)
						}
						model, err := member.Normalize()
						if err != nil || len(model.Queries) != 1 {
							t.Fatalf("valid %s assignment rejected: %v", operation, err)
						}
						normalized, err := json.Marshal(model)
						if err != nil || string(normalized) != string(before) {
							t.Fatalf("normalization changed valid assignment intent: %s, %v", normalized, err)
						}
						if digest, err := member.Digest(); err != nil || digest == "" {
							t.Fatalf("valid assignment lost logical digest: %q, %v", digest, err)
						}
						after, err := json.Marshal(member)
						if err != nil || string(before) != string(after) {
							t.Fatal("assignment normalization changed its input", err)
						}
						wrong := declaration.String("wrong")
						if value.Kind == declaration.TypeString {
							wrong = declaration.Int64(1)
						}
						if parameterized {
							query.Parameters[0].Type = wrong.Kind
							wrong = declaration.Value{Kind: wrong.Kind, Set: true, Parameter: "incoming"}
						}
						query.Assignments[0].Value = wrong
						if model, err := member.Normalize(); !errors.Is(err, declaration.ErrInvalidSchema) || !errors.Is(err, declaration.ErrTypeMismatch) || !reflect.DeepEqual(model, declaration.Model{}) {
							t.Fatalf("wrong %s assignment type accepted: kind=%s, %v", operation, wrong.Kind, err)
						}
						if digest, err := member.Digest(); !errors.Is(err, declaration.ErrInvalidSchema) || !errors.Is(err, declaration.ErrTypeMismatch) || digest != "" {
							t.Fatalf("wrong assignment type acquired digest %q, %v", digest, err)
						}
						query.Assignments[0] = declaration.Assignment{Column: "value", SetNull: true}
						query.Parameters = nil
						model, err = member.Normalize()
						if nullable {
							if err != nil || len(model.Queries) != 1 || !model.Queries[0].Assignments[0].SetNull {
								t.Fatalf("nullable %s NULL assignment rejected or lost: %v", operation, err)
							}
						} else if !errors.Is(err, declaration.ErrInvalidSchema) || !errors.Is(err, declaration.ErrTypeMismatch) || !reflect.DeepEqual(model, declaration.Model{}) {
							t.Fatalf("required %s NULL assignment accepted: %v", operation, err)
						}
					}
				}
			}
		})
	}
}

func TestNormalizeDefersImportedAssignmentTargets(t *testing.T) {
	for _, assignment := range []declaration.Assignment{
		{Column: "value", Value: declaration.String("incoming")},
		{Column: "value", SetNull: true},
		{Column: "value", Increment: true},
		{Column: "value", ReplacePrefix: declaration.PrefixReplacement{Prefix: declaration.String("old"), With: declaration.String("new")}},
	} {
		member := localAssignmentMember(declaration.Column{Type: declaration.TypeBool}, assignment)
		member.Imports = []string{"catalog.member/v1"}
		member.Queries[0].Table.Member = member.Imports[0]
		model, err := member.Normalize()
		if err != nil || len(model.Queries) != 1 || model.Queries[0].Table != member.Queries[0].Table || !reflect.DeepEqual(model.Queries[0].Assignments, member.Queries[0].Assignments) {
			t.Fatalf("imported assignment checked against unrelated local table: %v", err)
		}
		if digest, err := member.Digest(); err != nil || digest == "" {
			t.Fatalf("unresolved imported assignment lost logical digest: %q, %v", digest, err)
		}
		member.Tables = nil
		if _, err := member.Normalize(); err != nil {
			t.Fatalf("imported assignment requires a local table: %v", err)
		}
	}
}

func TestNormalizeValidatesLocalAssignmentForms(t *testing.T) {
	replacement := declaration.PrefixReplacement{Prefix: declaration.String("old"), With: declaration.String("new")}
	for _, test := range []struct {
		name       string
		column     declaration.Column
		assignment declaration.Assignment
		invalid    bool
		typeError  bool
	}{
		{"nullable NULL", declaration.Column{Type: declaration.TypeInt64, Nullable: true}, declaration.Assignment{SetNull: true}, false, false},
		{"required NULL", declaration.Column{Type: declaration.TypeInt64}, declaration.Assignment{SetNull: true}, true, true},
		{"increment", declaration.Column{Type: declaration.TypeInt64}, declaration.Assignment{Increment: true}, false, false},
		{"nullable increment", declaration.Column{Type: declaration.TypeInt64, Nullable: true}, declaration.Assignment{Increment: true}, true, true},
		{"wrong increment type", declaration.Column{Type: declaration.TypeString}, declaration.Assignment{Increment: true}, true, true},
		{"prefix replacement", declaration.Column{Type: declaration.TypeString}, declaration.Assignment{ReplacePrefix: replacement}, false, false},
		{"nullable prefix replacement", declaration.Column{Type: declaration.TypeString, Nullable: true}, declaration.Assignment{ReplacePrefix: replacement}, false, false},
		{"wrong prefix replacement type", declaration.Column{Type: declaration.TypeInt64}, declaration.Assignment{ReplacePrefix: replacement}, true, true},
		{"mixed NULL", declaration.Column{Type: declaration.TypeInt64}, declaration.Assignment{SetNull: true, Value: declaration.Int64(1)}, true, false},
		{"mixed increment", declaration.Column{Type: declaration.TypeInt64}, declaration.Assignment{Increment: true, Value: declaration.Int64(1)}, true, false},
		{"mixed prefix replacement", declaration.Column{Type: declaration.TypeInt64}, declaration.Assignment{Increment: true, ReplacePrefix: replacement}, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.assignment.Column = "value"
			member := localAssignmentMember(test.column, test.assignment)
			_, err := member.Normalize()
			if (err != nil) != test.invalid || errors.Is(err, declaration.ErrTypeMismatch) != test.typeError || errors.Is(err, declaration.ErrInvalidSchema) != test.invalid {
				t.Fatalf("assignment validation: %v", err)
			}
		})
	}
}
