package declaration_test

import (
	"testing"

	"github.com/plystra/data/declaration"
)

func TestNormalizeUUIDLiterals(t *testing.T) {
	for _, text := range []string{
		"00000000-0000-0000-0000-000000000000",
		"01234567-89ab-cdef-0123-456789abcdef",
		"FFFFFFFF-FFFF-FFFF-FFFF-FFFFFFFFFFFF",
	} {
		t.Run(text, func(t *testing.T) {
			value := declaration.UUID(text)
			member := uuidLiteralMember(value)
			model, err := member.Normalize()
			if err != nil {
				t.Fatal(err)
			}
			if model.Tables[0].Columns[0].Default != value || model.Tables[0].Constraints[0].Check.Value != value || model.Queries[0].Assignments[0].Value != value || model.Queries[1].Predicate.Value != value {
				t.Fatal("UUID literal changed during normalization")
			}
			before, err := declaration.DigestModel(model)
			if err != nil {
				t.Fatal(err)
			}
			member.Tables[0].Columns[0].Default.String = "11111111-1111-1111-1111-111111111111"
			after, err := member.Digest()
			if err != nil || before == after {
				t.Fatal("UUID literal missing from logical digest", err)
			}
			if model.Tables[0].Columns[0].Default != value {
				t.Fatal("normalized UUID default aliases authored model")
			}
		})
	}
}

func TestNormalizeRejectsInvalidUUIDLiterals(t *testing.T) {
	for _, text := range []string{
		"", "0123456789abcdef0123456789abcdef",
		"{01234567-89ab-cdef-0123-456789abcdef}",
		"urn:uuid:01234567-89ab-cdef-0123-456789abcdef",
		"01234567_89ab-cdef-0123-456789abcdef",
		"01234567-89ab-cdef-0123-456789abcdeg",
		"01234567-89ab-cdef-0123-456789abcde",
		"01234567-89ab-cdef-0123-456789abcdef ",
		"01234567-89ab-cdef-0123-456789abcd'0",
	} {
		for _, location := range []string{"default", "assignment", "predicate", "check"} {
			t.Run(location+"/"+text, func(t *testing.T) {
				member := uuidLiteralMember(declaration.Value{Kind: declaration.TypeUUID, Set: true, String: "00000000-0000-0000-0000-000000000000"})
				var value *declaration.Value
				switch location {
				case "default":
					value = &member.Tables[0].Columns[0].Default
				case "assignment":
					value = &member.Queries[0].Assignments[0].Value
				case "predicate":
					value = &member.Queries[1].Predicate.Value
				case "check":
					value = &member.Tables[0].Constraints[0].Check.Value
				}
				value.String = text
				if _, err := member.Normalize(); err == nil {
					t.Fatal("malformed UUID literal accepted")
				}
			})
		}
	}
	for _, change := range []func(*declaration.Value){
		func(v *declaration.Value) { v.Int64 = 1 },
		func(v *declaration.Value) { v.Uint64 = 1 },
		func(v *declaration.Value) { v.Float64 = 1 },
		func(v *declaration.Value) { v.Bool = true },
		func(v *declaration.Value) { v.Bytes = "00" },
	} {
		value := declaration.Value{Kind: declaration.TypeUUID, Set: true, String: "00000000-0000-0000-0000-000000000000"}
		change(&value)
		if _, err := uuidLiteralMember(value).Normalize(); err == nil {
			t.Fatal("UUID literal carrying another scalar payload accepted")
		}
	}
}

func uuidLiteralMember(value declaration.Value) declaration.Member[declaration.NoAccess] {
	return declaration.Member[declaration.NoAccess]{
		Namespace: "identities",
		Tables: []declaration.Table{{ID: "records",
			Columns: []declaration.Column{{ID: "id", Type: declaration.TypeUUID, Default: value}},
			Constraints: []declaration.Constraint{{ID: "fixed", Kind: declaration.ConstraintCheck, Check: declaration.Predicate{
				Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Value: value,
			}}},
		}},
		Queries: []declaration.Query{
			{ID: "insert", Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "records"}, Assignments: []declaration.Assignment{{Column: "id", Value: value}}},
			{ID: "read", Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: "records"}, Predicate: declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Value: value}},
		},
	}
}
