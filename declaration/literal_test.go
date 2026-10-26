package declaration_test

import (
	"errors"
	"math"
	"testing"

	"github.com/plystra/data/declaration"
)

func TestNormalizeClosedStaticLiterals(t *testing.T) {
	for _, value := range []declaration.Value{
		declaration.Bool(false), declaration.Bool(true), declaration.Bytes(""), declaration.Bytes("0027ff"),
		declaration.Float64(0), declaration.Float64(1.5), declaration.Int64(0), declaration.Int64(math.MinInt64),
		declaration.Uint64(0), declaration.Uint64(math.MaxUint64), declaration.String(""), declaration.String("O'Reilly\\path"),
		declaration.UUID("00000000-0000-0000-0000-000000000000"), declaration.Timestamp("0000-01-01T00:00:00+01:00"),
	} {
		if err := value.ValidateLiteral(); err != nil {
			t.Fatal("valid public literal rejected", err)
		}
		for _, location := range []string{"default", "assignment", "predicate"} {
			t.Run(string(value.Kind)+"/"+location, func(t *testing.T) {
				member := staticLiteralMember(value, location)
				if _, err := member.Normalize(); err != nil {
					t.Fatal("valid literal rejected", err)
				}
				if _, err := member.Digest(); err != nil {
					t.Fatal("valid literal cannot be digested", err)
				}
			})
		}
	}
}

func TestNormalizeRejectsMalformedStaticLiterals(t *testing.T) {
	for _, value := range []declaration.Value{
		{Kind: declaration.TypeBool, Set: true, Int64: 7},
		{Kind: declaration.TypeBytes, Set: true, Bytes: "00", String: "ignored"},
		{Kind: declaration.TypeFloat64, Set: true, Float64: 1.5, Uint64: 7},
		{Kind: declaration.TypeInt64, Set: true, Int64: 7, String: "ignored"},
		{Kind: declaration.TypeUint64, Set: true, Uint64: 7, Bool: true},
		{Kind: declaration.TypeString, Set: true, String: "text", Bytes: "00"},
		declaration.Bytes("not hex"), declaration.Bytes("0"), declaration.Float64(math.NaN()), declaration.Float64(math.Inf(1)), declaration.Float64(math.Inf(-1)),
	} {
		if err := value.ValidateLiteral(); !errors.Is(err, declaration.ErrInvalidSchema) {
			t.Fatalf("malformed public literal accepted: %#v, %v", value, err)
		}
		for _, location := range []string{"default", "assignment", "predicate"} {
			t.Run(string(value.Kind)+"/"+location, func(t *testing.T) {
				member := staticLiteralMember(value, location)
				if _, err := member.Normalize(); !errors.Is(err, declaration.ErrInvalidSchema) {
					t.Fatalf("malformed static literal accepted: %#v, %v", value, err)
				}
				if _, err := member.Digest(); !errors.Is(err, declaration.ErrInvalidSchema) {
					t.Fatalf("malformed literal received a digest: %v", err)
				}
			})
		}
	}
}

func staticLiteralMember(value declaration.Value, location string) declaration.Member[declaration.NoAccess] {
	table := declaration.Table{ID: "records", Columns: []declaration.Column{{ID: "value", Type: value.Kind}}}
	member := declaration.Member[declaration.NoAccess]{Namespace: "literals", Tables: []declaration.Table{table}}
	switch location {
	case "default":
		member.Tables[0].Columns[0].Default = value
	case "assignment":
		member.Queries = []declaration.Query{{ID: "write", Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "records"}, Assignments: []declaration.Assignment{{Column: "value", Value: value}}}}
	case "predicate":
		member.Queries = []declaration.Query{{ID: "read", Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: "records"}, Predicate: declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "value"}, Value: value}}}
	}
	return member
}
