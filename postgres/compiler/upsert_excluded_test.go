package compiler_test

import (
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestCompileQueriesLowersConflictUpdateForExcludedTable(t *testing.T) {
	for _, imported := range []bool{false, true} {
		member, _ := excludedUpsertFixture()
		members := []compiler.SchemaMember{member}
		if imported {
			target := compiler.SchemaMember{MemberID: "storage.records/v1", Resource: member.Resource, Model: declaration.Model{Namespace: "storage", Tables: member.Model.Tables}}
			members[0].Model.Tables = nil
			members[0].Model.Imports = []string{target.MemberID}
			for index := range members[0].Model.Queries {
				members[0].Model.Queries[index].Table.Member = target.MemberID
			}
			members = append(members, target)
		}
		queries, err := compiler.CompileQueries(members)
		if err != nil || len(queries) != 2 {
			t.Fatal("valid upsert rejected", err)
		}
		for _, query := range queries {
			if !strings.Contains(query.SQL, `."excluded" AS "target" (`) || !strings.Contains(query.SQL, `DO UPDATE SET "label" = EXCLUDED."label"`) || query.Digest != compiler.DigestSQL(query.SQL) {
				t.Fatalf("imported=%t: excluded target is ambiguous: %s", imported, query.SQL)
			}
		}
	}
}

func excludedUpsertFixture() (compiler.SchemaMember, analyzer.Root) {
	table := declaration.Table{ID: "excluded", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}, {ID: "label", Type: declaration.TypeString}},
		Constraints: []declaration.Constraint{{ID: "records-pk", Kind: declaration.ConstraintPrimaryKey, Columns: []string{"id"}}},
	}
	query := declaration.Query{ID: "upsert-count", Method: "UpsertCount", Operation: declaration.OperationInsert, Cardinality: declaration.CardinalityNone, Table: declaration.Ref{Symbol: table.ID},
		Parameters:  []declaration.Parameter{{ID: "id", Type: declaration.TypeInt64, GoField: "ID"}, {ID: "label", Type: declaration.TypeString, GoField: "Label"}},
		Assignments: []declaration.Assignment{{Column: "id", Value: declaration.Value{Kind: declaration.TypeInt64, Set: true, Parameter: "id"}}, {Column: "label", Value: declaration.Value{Kind: declaration.TypeString, Set: true, Parameter: "label"}}},
		Conflict:    declaration.Conflict{Constraint: "records-pk", Action: declaration.ConflictDoUpdate, UpdateColumns: []string{"label"}},
	}
	returning := query
	returning.ID, returning.Method, returning.Cardinality = "upsert-one", "UpsertOne", declaration.CardinalityExactlyOne
	returning.Returning = []declaration.Projection{{Column: "id"}, {Column: "label"}}
	returning.Results = []declaration.ResultField{{ID: "id", Source: "id", Type: declaration.TypeInt64, GoField: "ID"}, {ID: "label", Source: "label", Type: declaration.TypeString, GoField: "Label"}}
	model := declaration.Model{Namespace: "upserts", Tables: []declaration.Table{table}, Queries: []declaration.Query{query, returning}}
	root := analyzer.Root{MemberID: "upserts.records/v1", AccessID: "upserts.access/v1", AccessType: "Resource", AccessPackage: "example.com/upsertfixture/contract", Model: model,
		QueryMethods: []analyzer.QueryMethod{
			{Name: query.Method, Cardinality: query.Cardinality, RequestPackage: "example.com/upsertfixture/contract", RequestType: "Request"},
			{Name: returning.Method, Cardinality: returning.Cardinality, RequestPackage: "example.com/upsertfixture/contract", RequestType: "Request", RowPackage: "example.com/upsertfixture/contract", RowType: "Row"},
		},
	}
	return compiler.SchemaMember{MemberID: root.MemberID, Resource: "database.primary", Model: model}, root
}
