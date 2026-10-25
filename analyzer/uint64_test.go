package analyzer_test

import (
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
)

func TestAnalyzeUint64AccessFields(t *testing.T) {
	const body = `package model
import (
 "github.com/plystra/data/database"
 "github.com/plystra/data/declaration"
)
//plystra:data accounts.reader/v1
var Reader = declaration.Member[database.Resource]{
 Namespace: "accounts",
 Tables: []declaration.Table{{ID: "users", Columns: []declaration.Column{{ID: "id", Type: "uint64"}, {ID: "optional", Type: "uint64", Nullable: true}}}},
 Queries: []declaration.Query{{ID: "read", Method: "Read", Cardinality: "exactly_one", Operation: "select", Table: declaration.Ref{Symbol: "users"},
  Parameters: []declaration.Parameter{{ID: "id", GoField: "ID", Type: "uint64"}},
  Predicate: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Kind: "uint64", Set: true, Parameter: "id"}},
  Projection: []declaration.Projection{{Column: "id"}, {Column: "optional"}},
  Results: []declaration.ResultField{{ID: "id", GoField: "ID", Source: "id", Type: "uint64"}, {ID: "optional", GoField: "Optional", Source: "optional", Type: "uint64", Nullable: true}},
 }},
}`
	const contract = "package database\nimport \"context\"\ntype Request struct{ ID uint64 }\ntype Row struct{ ID uint64; Optional *uint64 }\ntype Resource interface{ Read(context.Context, Request) (Row, error) }\n"
	for _, test := range []struct {
		name, contract string
		valid          bool
	}{
		{"unsigned", contract, true},
		{"signed request", strings.Replace(contract, "Request struct{ ID uint64", "Request struct{ ID int64", 1), false},
		{"signed result", strings.Replace(contract, "Row struct{ ID uint64", "Row struct{ ID int64", 1), false},
		{"non-null result", strings.Replace(contract, "Optional *uint64", "Optional uint64", 1), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			snapshot := sourceSnapshot(body, analyzer.ResourceContract{ImportPath: "github.com/plystra/data/database", TypeName: "Resource", ID: resourceID})
			snapshot.Packages[1].Files[0].Content = []byte(test.contract)
			result, err := analyzer.Analyze(snapshot)
			if err != nil || result.Valid != test.valid || (!test.valid && !hasCode(result, analyzer.CodeAccessContractMismatch)) {
				t.Fatalf("unsigned access mapping = %#v, %v", result, err)
			}
		})
	}
}
