package main

import (
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/protocol"
)

func TestCompilerCommandValidatesDistinct(t *testing.T) {
	declarations := `package declaration
type NoAccess struct{}
type Member[T any] struct { Namespace string; Tables []Table; Queries []Query }
type Table struct { ID string; Columns []Column }
type Column struct { ID string; Type string }
type Ref struct { Member string; Symbol string }
type Projection struct { Column string }
type ResultField struct { ID string; Source string; Type string }
type Ordering struct { Column string; Direction string }
type Query struct { ID string; Operation string; Distinct bool; Table Ref; Projection []Projection; Results []ResultField; Ordering []Ordering }
`
	source := `package model
import "github.com/plystra/data/declaration"
//plystra:data pages.member/v1
var Pages = declaration.Member[declaration.NoAccess]{Namespace: "pages",
 Tables: []declaration.Table{{ID: "records", Columns: []declaration.Column{{ID: "title", Type: "string"}, {ID: "space", Type: "string"}}}},
 Queries: []declaration.Query{{ID: "list", Operation: "select", Distinct: true, Table: declaration.Ref{Symbol: "records"},
  Projection: []declaration.Projection{{Column: "title"}},
  Results: []declaration.ResultField{{ID: "title", Source: "title", Type: "string"}},
  Ordering: []declaration.Ordering{{Column: "title", Direction: "asc"}},
 }},
}`
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{name: "valid"},
		{"unprojected ordering", `Ordering{{Column: "title"`, `Ordering{{Column: "space"`, analyzer.CodeInvalidRootShape},
		{"wrong bool", `Distinct: true`, `Distinct: 1`, analyzer.CodeTypeCheck},
		{"mutation", `Operation: "select"`, `Operation: "delete"`, analyzer.CodeInvalidRootShape},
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
				{ImportPath: "example.com/pages/model", RootEligibility: analyzer.RootEligible, Files: []analyzer.SourceFile{{Path: "model.go", Content: []byte(modified)}}},
			}})
			if test.code == "" {
				if response.Status != protocol.StatusSucceeded || !response.Output.Valid || len(response.Output.Roots) != 1 || !response.Output.Roots[0].Model.Queries[0].Distinct {
					t.Fatalf("valid DISTINCT rejected or lost: %#v", response.Diagnostics)
				}
				return
			}
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatal("invalid DISTINCT accepted")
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
