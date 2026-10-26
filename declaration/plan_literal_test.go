package declaration_test

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"testing"

	"github.com/plystra/data/declaration"
)

func literalPlanMember(value declaration.Value) declaration.Member[declaration.NoAccess] {
	return declaration.Member[declaration.NoAccess]{Namespace: "literals",
		Tables: []declaration.Table{{ID: "records", Columns: []declaration.Column{{ID: "value", Type: value.Kind}}}},
		Queries: []declaration.Query{{ID: "read", Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: "records"},
			Parameters: []declaration.Parameter{{ID: "value", Type: value.Kind}},
			Predicate:  declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "value"}, Value: declaration.Value{Kind: value.Kind, Set: true, Parameter: "value"}},
		}},
		Plans: []declaration.Plan{{ID: "read-plan", Statements: []declaration.PlanStatement{{ID: "read", Query: declaration.Ref{Symbol: "read"}, Cardinality: declaration.CardinalityMany,
			Bindings: []declaration.PlanBinding{{Parameter: "value", Value: value}},
		}}}},
	}
}

func TestNormalizePlanLiteralBindings(t *testing.T) {
	for _, value := range []declaration.Value{
		declaration.Bool(false), declaration.Bool(true), declaration.Bytes(""), declaration.Bytes("0027ff"),
		declaration.Float64(0), declaration.Float64(1.5), declaration.Int64(0), declaration.Int64(math.MinInt64),
		declaration.Uint64(0), declaration.Uint64(math.MaxUint64), declaration.String(""), declaration.String("' OR true; --"),
		declaration.UUID("00000000-0000-0000-0000-000000000000"), declaration.UUID("01000000-0000-0000-0000-0000000000ff"),
		declaration.Timestamp("0001-01-01T00:00:00Z"), {Kind: declaration.TypeTimestamp, Set: true, String: "2026-10-26T01:02:03.123456789+09:00"},
	} {
		t.Run(string(value.Kind)+"/"+value.String+value.Bytes, func(t *testing.T) {
			member := literalPlanMember(value)
			model, err := member.Normalize()
			if err != nil || model.Plans[0].Statements[0].Bindings[0].Value != value {
				t.Fatalf("literal binding rejected or changed: %#v, %v", value, err)
			}
			encoded, err := json.Marshal(model)
			if err != nil {
				t.Fatal(err)
			}
			var decoded declaration.Model
			if err := json.Unmarshal(encoded, &decoded); err != nil || !reflect.DeepEqual(model.Plans[0].Statements[0].Bindings, decoded.Plans[0].Statements[0].Bindings) {
				t.Fatalf("literal JSON round trip: %v", err)
			}
			before, err := member.Digest()
			if err != nil {
				t.Fatal(err)
			}
			member.Plans[0].Statements[0].Bindings[0].Value = declaration.Value{}
			if model.Plans[0].Statements[0].Bindings[0].Value != value {
				t.Fatal("normalized literal aliases authored binding")
			}
			if _, err := member.Digest(); !errors.Is(err, declaration.ErrInvalidSchema) {
				t.Fatal("missing source accepted", err)
			}
			member.Plans[0].Statements[0].Bindings[0].Value = value
			member.Plans[0].Statements[0].Bindings[0].Value.Set = false
			if _, err := member.Digest(); err == nil {
				t.Fatal("unset literal received a digest", before)
			}
		})
	}
	member := literalPlanMember(declaration.Int64(1))
	before, err := member.Digest()
	if err != nil {
		t.Fatal(err)
	}
	member.Plans[0].Statements[0].Bindings[0].Value.Int64 = 2
	if after, err := member.Digest(); err != nil || before == after {
		t.Fatal("literal payload did not bind digest", err)
	}
}

func TestNormalizePlanRejectsInvalidLiteralBindings(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*declaration.PlanBinding)
	}{
		{"input and literal", func(b *declaration.PlanBinding) { b.FromParameter = "input" }},
		{"result and literal", func(b *declaration.PlanBinding) { b.FromStatement, b.FromResult = "earlier", "id" }},
		{"partial result and literal", func(b *declaration.PlanBinding) { b.FromResult = "id" }},
		{"parameter in value", func(b *declaration.PlanBinding) { b.Value.Parameter = "input" }},
		{"ignored fields", func(b *declaration.PlanBinding) { b.Value.String = "ignored" }},
		{"wrong scalar", func(b *declaration.PlanBinding) { b.Value = declaration.Bool(false) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			member := literalPlanMember(declaration.Int64(0))
			test.edit(&member.Plans[0].Statements[0].Bindings[0])
			if _, err := member.Normalize(); !errors.Is(err, declaration.ErrInvalidSchema) {
				t.Fatal("invalid literal accepted", err)
			}
		})
	}
	for _, value := range []declaration.Value{
		{Kind: declaration.TypeBytes, Set: true, Bytes: "not hex"}, declaration.Float64(math.NaN()), declaration.Float64(math.Inf(1)),
		declaration.String("a\x00b"), declaration.String(string([]byte{255})),
		{Kind: declaration.TypeUUID, Set: true, String: "invalid"}, {Kind: declaration.TypeTimestamp, Set: true, String: "now"},
	} {
		if _, err := literalPlanMember(value).Normalize(); err == nil {
			t.Fatalf("invalid literal accepted: %#v", value)
		}
	}
}

func TestPlanBindingWithoutLiteralPreservesJSON(t *testing.T) {
	encoded, err := json.Marshal(declaration.PlanBinding{Parameter: "id", FromParameter: "input"})
	if err != nil || string(encoded) != `{"parameter":"id","from_parameter":"input"}` {
		t.Fatalf("ordinary binding gained a literal field: %s, %v", encoded, err)
	}
}
