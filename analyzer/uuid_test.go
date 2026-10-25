package analyzer_test

import (
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
)

func TestAnalyzeUUIDAccessFields(t *testing.T) {
	const body = `package model
import (
 "github.com/plystra/data/database"
 "github.com/plystra/data/declaration"
)
//plystra:data accounts.reader/v1
var Reader = declaration.Member[database.Resource]{
 Namespace: "accounts",
 Tables: []declaration.Table{{ID: "users", Columns: []declaration.Column{{ID: "id", Type: "uuid"}, {ID: "optional", Type: "uuid", Nullable: true}}}},
 Queries: []declaration.Query{{ID: "read", Method: "Read", Cardinality: "exactly_one", Operation: "select", Table: declaration.Ref{Symbol: "users"},
  Parameters: []declaration.Parameter{{ID: "id", GoField: "ID", Type: "uuid"}},
  Predicate: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Kind: "uuid", Set: true, Parameter: "id"}},
  Projection: []declaration.Projection{{Column: "id"}, {Column: "optional"}},
  Results: []declaration.ResultField{{ID: "id", GoField: "ID", Source: "id", Type: "uuid"}, {ID: "optional", GoField: "Optional", Source: "optional", Type: "uuid", Nullable: true}},
 }},
}`
	const contract = "package database\nimport \"context\"\ntype Request struct{ ID [16]byte }\ntype Row struct{ ID [16]byte; Optional *[16]byte }\ntype Resource interface{ Read(context.Context, Request) (Row, error) }\n"
	for _, test := range []struct {
		name, contract string
		valid          bool
	}{
		{"uuid", contract, true},
		{"string request", strings.Replace(contract, "Request struct{ ID [16]byte", "Request struct{ ID string", 1), false},
		{"slice result", strings.Replace(contract, "Row struct{ ID [16]byte", "Row struct{ ID []byte", 1), false},
		{"wrong array length", strings.Replace(contract, "Row struct{ ID [16]byte", "Row struct{ ID [15]byte", 1), false},
		{"non-null result", strings.Replace(contract, "Optional *[16]byte", "Optional [16]byte", 1), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			snapshot := sourceSnapshot(body, analyzer.ResourceContract{ImportPath: "github.com/plystra/data/database", TypeName: "Resource", ID: resourceID})
			snapshot.Packages[1].Files[0].Content = []byte(test.contract)
			result, err := analyzer.Analyze(snapshot)
			if err != nil || result.Valid != test.valid || (!test.valid && !hasCode(result, analyzer.CodeAccessContractMismatch)) {
				t.Fatalf("UUID access mapping = %#v, %v", result, err)
			}
		})
	}
}
