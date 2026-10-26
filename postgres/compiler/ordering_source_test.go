package compiler_test

import (
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestCompileOrderingRetainsSourceColumnWithCollidingOutput(t *testing.T) {
	for _, imported := range []bool{false, true} {
		members, root := orderingSourceFixture(imported)
		queries, err := compiler.CompileQueries(members)
		if err != nil || len(queries) != 1 || !strings.Contains(queries[0].SQL, `ORDER BY "records"."id" ASC LIMIT 1`) {
			t.Fatalf("imported=%t: source ordering changed: %#v, %v", imported, queries, err)
		}
		roots := []analyzer.Root{root}
		if imported {
			target := members[1]
			roots = append(roots, analyzer.Root{MemberID: target.MemberID, Model: target.Model, MigrationOnly: true, AccessPackage: "github.com/plystra/data/declaration", AccessType: "NoAccess"})
		}
		providers, err := compiler.CompileAccessProviders(members, roots)
		if err != nil || len(providers) != 1 || !strings.Contains(providers[0].Source, `ORDER BY \"records\".\"id\" ASC LIMIT 1`) {
			t.Fatalf("imported=%t: provider lost source ordering: %#v, %v", imported, providers, err)
		}
	}
}

func orderingSourceFixture(imported bool) ([]compiler.SchemaMember, analyzer.Root) {
	query := declaration.Query{ID: "read", Method: "Read", Cardinality: declaration.CardinalityMany, Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: "records"},
		Projection: []declaration.Projection{{Column: "id", Alias: "source-id"}, {Column: "score", Alias: "id"}},
		Results:    []declaration.ResultField{{ID: "id", Source: "source-id", Type: declaration.TypeInt64, GoField: "ID"}, {ID: "score", Source: "id", Type: declaration.TypeInt64, GoField: "Score"}},
		Ordering:   []declaration.Ordering{{Column: "id", Direction: declaration.OrderingAscending}}, HasLimit: true, Limit: 1,
	}
	member := compiler.SchemaMember{MemberID: "ordering.records/v1", Resource: "database.primary", Model: declaration.Model{Namespace: "ordering",
		Tables:  []declaration.Table{{ID: "records", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}, {ID: "score", Type: declaration.TypeInt64}}}},
		Queries: []declaration.Query{query},
	}}
	members := []compiler.SchemaMember{member}
	if imported {
		target := compiler.SchemaMember{MemberID: "storage.records/v1", Resource: member.Resource, Model: declaration.Model{Namespace: "storage", Tables: member.Model.Tables}}
		members[0].Model.Tables = nil
		members[0].Model.Imports = []string{target.MemberID}
		members[0].Model.Queries[0].Table.Member = target.MemberID
		members[0].Model.Queries[0].Ordering[0].Table = members[0].Model.Queries[0].Table
		members = append(members, target)
	}
	root := analyzer.Root{MemberID: member.MemberID, AccessID: "ordering.access/v1", AccessPackage: "example.com/orderingfixture/contract", AccessType: "Resource", Model: members[0].Model,
		QueryMethods: []analyzer.QueryMethod{{Name: "Read", Cardinality: declaration.CardinalityMany, RequestPackage: "example.com/orderingfixture/contract", RequestType: "Request", RowPackage: "example.com/orderingfixture/contract", RowType: "Row"}},
	}
	return members, root
}
