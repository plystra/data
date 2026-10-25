package declaration_test

import (
	"testing"

	"github.com/plystra/data/declaration"
)

func TestNormalizeTimestampLiterals(t *testing.T) {
	for _, text := range []string{
		"0001-01-01T00:00:00Z",
		"1969-12-31T23:59:59.999999999Z",
		"2026-10-25T12:34:56.123456789+09:00",
		"0000-02-29T12:00:00Z",
		"9999-12-31T23:59:59-01:00",
	} {
		t.Run(text, func(t *testing.T) {
			value := declaration.Timestamp(text)
			member := timestampLiteralMember(value)
			model, err := member.Normalize()
			if err != nil {
				t.Fatal(err)
			}
			if model.Tables[0].Columns[0].Default != value || model.Tables[0].Constraints[0].Check.Value != value || model.Queries[0].Assignments[0].Value != value || model.Queries[1].Predicate.Value != value {
				t.Fatal("timestamp literal changed during normalization")
			}
			before, err := declaration.DigestModel(model)
			if err != nil {
				t.Fatal(err)
			}
			member.Tables[0].Columns[0].Default.String = "2027-01-01T00:00:00Z"
			after, err := member.Digest()
			if err != nil || before == after || model.Tables[0].Columns[0].Default != value {
				t.Fatal("timestamp literal digest or copy mismatch", err)
			}
		})
	}
}

func TestNormalizeRejectsInvalidTimestampLiterals(t *testing.T) {
	for _, text := range []string{"", "infinity", "-infinity", "now", "today", "2026-10-25", "2026-10-25T12:00:00", "2026-02-29T12:00:00Z", "2026-10-25T24:00:00Z", "2026-10-25T12:00:00+25:00", "2026-10-25T12:00:00Z'", "2026-10-25T12:00:00Z "} {
		for _, location := range []string{"default", "assignment", "predicate", "check"} {
			t.Run(location+"/"+text, func(t *testing.T) {
				member := timestampLiteralMember(declaration.Value{Kind: declaration.TypeTimestamp, Set: true, String: "0001-01-01T00:00:00Z"})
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
					t.Fatal("invalid timestamp literal accepted")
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
		value := declaration.Value{Kind: declaration.TypeTimestamp, Set: true, String: "0001-01-01T00:00:00Z"}
		change(&value)
		if _, err := timestampLiteralMember(value).Normalize(); err == nil {
			t.Fatal("timestamp literal with another scalar payload accepted")
		}
	}
}

func timestampLiteralMember(value declaration.Value) declaration.Member[declaration.NoAccess] {
	member := uuidLiteralMember(value)
	member.Tables[0].Columns[0].Type = declaration.TypeTimestamp
	return member
}
