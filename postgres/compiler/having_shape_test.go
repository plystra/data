package compiler_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestGroupedHavingRejectsIgnoredValues(t *testing.T) {
	values := []struct {
		name  string
		value declaration.Value
	}{
		{"kind", declaration.Value{Kind: declaration.TypeInt64}},
		{"parameter", declaration.Value{Kind: declaration.TypeInt64, Parameter: "minimum"}},
		{"bool", declaration.Value{Bool: true}},
		{"bytes", declaration.Value{Bytes: "00"}},
		{"float64", declaration.Value{Float64: 1.5}},
		{"int64", declaration.Value{Int64: 1}},
		{"uint64", declaration.Value{Uint64: 1}},
		{"string", declaration.Value{String: "unused"}},
	}
	for _, kind := range []declaration.PredicateKind{
		declaration.PredicateEqual, declaration.PredicateNotEqual,
		declaration.PredicateLess, declaration.PredicateLessEqual,
		declaration.PredicateGreater, declaration.PredicateGreaterEqual,
		declaration.PredicateIsNull, declaration.PredicateIsNotNull,
	} {
		for _, value := range values {
			t.Run(string(kind)+"/"+value.name, func(t *testing.T) {
				predicate := declaration.Predicate{Kind: kind, Left: declaration.ColumnRef{Column: "total"}, Value: value.value}
				if kind != declaration.PredicateIsNull && kind != declaration.PredicateIsNotNull {
					predicate.Right = declaration.ColumnRef{Column: "total"}
				}
				for _, nested := range []bool{false, true} {
					member := groupedHavingMember(predicate)
					if value.value.Parameter == "" {
						member.Queries[0].Parameters = nil
					}
					if nested {
						member.Queries[0].Having = declaration.Predicate{Kind: declaration.PredicateAnd, Items: []declaration.Predicate{
							{Kind: declaration.PredicateIsNotNull, Left: declaration.ColumnRef{Column: "region"}},
							{Kind: declaration.PredicateOr, Items: []declaration.Predicate{predicate, predicate}},
						}}
					}
					if _, err := member.Normalize(); !errors.Is(err, declaration.ErrInvalidSchema) {
						t.Fatalf("Normalize (nested=%v) = %v, want invalid schema", nested, err)
					}
					artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{{MemberID: "rollups.member/v1", Resource: "database.primary", Model: declaration.Model{
						Namespace: member.Namespace, Tables: member.Tables, Queries: member.Queries,
					}}})
					if !errors.Is(err, compiler.ErrQueryCompilation) || len(artifacts) != 0 {
						t.Fatalf("CompileQueries (nested=%v) = %#v, %v", nested, artifacts, err)
					}
				}
			})
		}
	}
}

func TestGroupedHavingPreservesValidOperands(t *testing.T) {
	for _, test := range []struct {
		name      string
		predicate declaration.Predicate
		want      string
	}{
		{"parameter", declaration.Predicate{Kind: declaration.PredicateGreater, Left: declaration.ColumnRef{Column: "total"}, Value: declaration.Value{Kind: declaration.TypeInt64, Set: true, Parameter: "minimum"}}, `HAVING COUNT("id") > $1`},
		{"literal", declaration.Predicate{Kind: declaration.PredicateGreater, Left: declaration.ColumnRef{Column: "total"}, Value: declaration.Int64(0)}, `HAVING COUNT("id") > 0`},
		{"output", declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "total"}, Right: declaration.ColumnRef{Column: "total"}}, `HAVING COUNT("id") = COUNT("id")`},
		{"null", declaration.Predicate{Kind: declaration.PredicateIsNull, Left: declaration.ColumnRef{Column: "region"}}, `HAVING "region" IS NULL`},
		{"not null", declaration.Predicate{Kind: declaration.PredicateIsNotNull, Left: declaration.ColumnRef{Column: "region"}}, `HAVING "region" IS NOT NULL`},
	} {
		t.Run(test.name, func(t *testing.T) {
			member := groupedHavingMember(test.predicate)
			if test.predicate.Value.Parameter == "" {
				member.Queries[0].Parameters = nil
			}
			model, err := member.Normalize()
			if err != nil {
				t.Fatal(err)
			}
			artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{{MemberID: "rollups.member/v1", Resource: "database.primary", Model: model}})
			if err != nil || len(artifacts) != 1 || !strings.Contains(artifacts[0].SQL, test.want) {
				t.Fatalf("CompileQueries = %#v, %v; want %s", artifacts, err, test.want)
			}
		})
	}
}

func groupedHavingMember(predicate declaration.Predicate) declaration.Member[struct{}] {
	return declaration.Member[struct{}]{
		Namespace: "rollups",
		Tables: []declaration.Table{{ID: "records", Columns: []declaration.Column{
			{ID: "id", Type: declaration.TypeInt64}, {ID: "region", Type: declaration.TypeString, Nullable: true},
		}}},
		Queries: []declaration.Query{{
			ID: "groups", Method: "Groups", Cardinality: declaration.CardinalityMany,
			Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: "records"},
			Parameters: []declaration.Parameter{{ID: "minimum", GoField: "Minimum", Type: declaration.TypeInt64}},
			Projection: []declaration.Projection{{Column: "region"}, {Aggregate: declaration.AggregateCount, Column: "id", Alias: "total"}},
			GroupBy:    []declaration.ColumnRef{{Column: "region"}},
			Having:     predicate,
			Results: []declaration.ResultField{
				{ID: "region", Source: "region", GoField: "Region", Type: declaration.TypeString, Nullable: true},
				{ID: "total", Source: "total", GoField: "Total", Type: declaration.TypeInt64},
			},
		}},
	}
}
