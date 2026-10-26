package main

import (
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/protocol"
)

func TestCompilerCommandValidatesTextContains(t *testing.T) {
	testCompilerCommandValidatesTextPredicate(t, "contains")
}

func TestCompilerCommandValidatesTextSuffix(t *testing.T) {
	testCompilerCommandValidatesTextPredicate(t, "ends-with")
}

func testCompilerCommandValidatesTextPredicate(t *testing.T, kind string) {
	t.Helper()
	declarations := `package declaration
type NoAccess struct{}
type Member[T any] struct { Namespace string; Tables []Table; Queries []Query }
type Table struct { ID string; Columns []Column }
type Column struct { ID string; Type string }
type Ref struct { Member string; Symbol string }
type ColumnRef struct { Table Ref; Column string }
type Parameter struct { ID string; Type string }
type Value struct { Kind string; Set bool; Parameter string }
type Predicate struct { Kind string; Left ColumnRef; Right ColumnRef; Value Value }
type Query struct { ID string; Operation string; Table Ref; Parameters []Parameter; Predicate Predicate }
`
	source := `package model
import "github.com/plystra/data/declaration"
//plystra:data contains.member/v1
var Texts = declaration.Member[declaration.NoAccess]{Namespace: "texts",
 Tables: []declaration.Table{{ID: "nodes", Columns: []declaration.Column{{ID: "path", Type: "string"}}}},
 Queries: []declaration.Query{{ID: "list", Operation: "select", Table: declaration.Ref{Symbol: "nodes"},
  Parameters: []declaration.Parameter{{ID: "needle", Type: "string"}},
  Predicate: declaration.Predicate{Kind: "contains", Left: declaration.ColumnRef{Column: "path"}, Value: declaration.Value{Kind: "string", Set: true, Parameter: "needle"}},
 }},
}`
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{name: "valid"},
		{"non-text column", `ID: "path", Type: "string"`, `ID: "path", Type: "int64"`, analyzer.CodeTypeCheck},
		{"missing parameter", `Parameter: "needle"`, `Parameter: "missing"`, analyzer.CodeUnresolvedReference},
		{"right column", `Kind: "contains", Left:`, `Kind: "contains", Right: declaration.ColumnRef{Column: "path"}, Left:`, analyzer.CodeInvalidRootShape},
	} {
		t.Run(test.name, func(t *testing.T) {
			modified := source
			if test.from != "" {
				modified = strings.ReplaceAll(source, test.from, test.to)
				if modified == source {
					t.Fatal("source mutation did not apply")
				}
			}
			modified = strings.ReplaceAll(modified, `Kind: "contains"`, `Kind: "`+kind+`"`)
			response := runAnalyzeSnapshot(t, analyzer.Snapshot{Packages: []analyzer.Package{
				{ImportPath: "github.com/plystra/data/declaration", RootEligibility: analyzer.RootSupport, Files: []analyzer.SourceFile{{Path: "declaration.go", Content: []byte(declarations)}}},
				{ImportPath: "example.com/needle/model", RootEligibility: analyzer.RootEligible, Files: []analyzer.SourceFile{{Path: "model.go", Content: []byte(modified)}}},
			}})
			if test.code == "" {
				if response.Status != protocol.StatusSucceeded || !response.Output.Valid || len(response.Output.Roots) != 1 {
					t.Fatalf("valid needle rejected: %#v", response.Diagnostics)
				}
				if string(response.Output.Roots[0].Model.Queries[0].Predicate.Kind) != kind {
					t.Fatal("accepted analysis lost needle intent")
				}
				return
			}
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatal("invalid needle accepted")
			}
			for _, diagnostic := range response.Diagnostics {
				if diagnostic.Code == test.code {
					return
				}
			}
			t.Fatalf("missing %s diagnostic: %#v", test.code, response.Diagnostics)
		})
	}
}
