package analyzer_test

import (
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/declaration"
)

const uuidLiteralSource = `package model
import (
 "github.com/plystra/data/database"
 "github.com/plystra/data/declaration"
)
const identity string = "01234567-89AB-CDEF-0123-456789ABCDEF"
//plystra:data identities.records/v1
var Records = declaration.Member[database.Resource]{Namespace: "identities",
 Tables: []declaration.Table{{ID: "records", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeUUID, Default: declaration.Value{Kind: declaration.TypeUUID, Set: true, String: identity}}},
  Constraints: []declaration.Constraint{{ID: "fixed", Kind: "check", Check: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Kind: declaration.TypeUUID, Set: true, String: identity}}}},
 }},
 Queries: []declaration.Query{{ID: "read", Method: "Read", Cardinality: "many", Operation: "select", Table: declaration.Ref{Symbol: "records"},
  Projection: []declaration.Projection{{Column: "id"}}, Results: []declaration.ResultField{{ID: "id", GoField: "ID", Source: "id", Type: declaration.TypeUUID}},
  Predicate: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Kind: declaration.TypeUUID, Set: true, String: identity}},
 }},
}
`

func uuidLiteralSnapshot(body string) analyzer.Snapshot {
	snapshot := sourceSnapshot(body, analyzer.ResourceContract{ImportPath: "github.com/plystra/data/database", TypeName: "Resource", ID: resourceID})
	snapshot.Packages[1].Files[0].Content = []byte("package database\nimport \"context\"\ntype Request struct{}\ntype Row struct{ID [16]byte}\ntype Resource interface{ Read(context.Context, Request) ([]Row, error) }\n")
	return snapshot
}

func TestAnalyzeUUIDLiterals(t *testing.T) {
	result, err := analyzer.Analyze(uuidLiteralSnapshot(uuidLiteralSource))
	if err != nil || !result.Valid || len(result.Roots) != 1 {
		t.Fatalf("UUID source rejected: %v, %v", err, result.Diagnostics)
	}
	model := result.Roots[0].Model
	want := declaration.UUID("01234567-89AB-CDEF-0123-456789ABCDEF")
	if model.Tables[0].Columns[0].Default != want || model.Tables[0].Constraints[0].Check.Value != want || model.Queries[0].Predicate.Value != want || len(result.Roots[0].QueryMethods) != 1 {
		t.Fatal("UUID constant or typed access mapping lost")
	}
	for _, text := range []string{"", "0123456789abcdef0123456789abcdef", "01234567-89ab-cdef-0123-456789abcdeg"} {
		body := strings.ReplaceAll(uuidLiteralSource, "01234567-89AB-CDEF-0123-456789ABCDEF", text)
		result, err := analyzer.Analyze(uuidLiteralSnapshot(body))
		if err != nil || result.Valid || len(result.Diagnostics) == 0 {
			t.Fatalf("malformed UUID source accepted: %v, %v", err, result.Diagnostics)
		}
	}
}

func TestAnalyzeUUIDLiteralHelperRemainsUnsupported(t *testing.T) {
	body := strings.Replace(uuidLiteralSource, "Default: declaration.Value{Kind: declaration.TypeUUID, Set: true, String: identity}", "Default: declaration.UUID(identity)", 1)
	snapshot := uuidLiteralSnapshot(body)
	snapshot.Packages[0].Files[0].Content = append(snapshot.Packages[0].Files[0].Content, []byte("\nfunc UUID(value string) Value { return Value{Kind: TypeUUID, Set: true, String: value} }\n")...)
	result, err := analyzer.Analyze(snapshot)
	if err != nil || result.Valid || !hasCode(result, analyzer.CodeUnsupportedExpression) {
		t.Fatalf("UUID helper call changed the authored grammar: %v, %v", err, result.Diagnostics)
	}
}
