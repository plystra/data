package main

import (
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/protocol"
)

func TestCompilerCommandValidatesTextPrefix(t *testing.T) {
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
//plystra:data prefix.member/v1
var Prefixes = declaration.Member[declaration.NoAccess]{Namespace: "prefixes",
 Tables: []declaration.Table{{ID: "nodes", Columns: []declaration.Column{{ID: "path", Type: "string"}}}},
 Queries: []declaration.Query{{ID: "list", Operation: "select", Table: declaration.Ref{Symbol: "nodes"},
  Parameters: []declaration.Parameter{{ID: "prefix", Type: "string"}},
  Predicate: declaration.Predicate{Kind: "starts-with", Left: declaration.ColumnRef{Column: "path"}, Value: declaration.Value{Kind: "string", Set: true, Parameter: "prefix"}},
 }},
}`
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{name: "valid"},
		{"non-text column", `ID: "path", Type: "string"`, `ID: "path", Type: "int64"`, analyzer.CodeTypeCheck},
		{"missing parameter", `Parameter: "prefix"`, `Parameter: "missing"`, analyzer.CodeUnresolvedReference},
		{"right column", `Kind: "starts-with", Left:`, `Kind: "starts-with", Right: declaration.ColumnRef{Column: "path"}, Left:`, analyzer.CodeInvalidRootShape},
	} {
		t.Run(test.name, func(t *testing.T) {
			modified := source
			if test.from != "" {
				modified = strings.ReplaceAll(source, test.from, test.to)
				if modified == source {
					t.Fatal("source mutation did not apply")
				}
			}
			response := runAnalyzeSnapshot(t, analyzer.Snapshot{Packages: []analyzer.Package{
				{ImportPath: "github.com/plystra/data/declaration", RootEligibility: analyzer.RootSupport, Files: []analyzer.SourceFile{{Path: "declaration.go", Content: []byte(declarations)}}},
				{ImportPath: "example.com/prefix/model", RootEligibility: analyzer.RootEligible, Files: []analyzer.SourceFile{{Path: "model.go", Content: []byte(modified)}}},
			}})
			if test.code == "" {
				if response.Status != protocol.StatusSucceeded || !response.Output.Valid || len(response.Output.Roots) != 1 {
					t.Fatalf("valid prefix rejected: %#v", response.Diagnostics)
				}
				if response.Output.Roots[0].Model.Queries[0].Predicate.Kind != "starts-with" {
					t.Fatal("accepted analysis lost prefix intent")
				}
				return
			}
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatal("invalid prefix accepted")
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
