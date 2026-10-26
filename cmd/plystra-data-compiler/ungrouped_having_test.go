package main

import (
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/protocol"
)

func TestCompilerCommandValidatesUngroupedHaving(t *testing.T) {
	declarations := `package declaration
type NoAccess struct{}
type Member[T any] struct { Namespace string; Tables []Table; Queries []Query }
type Table struct { ID string; Columns []Column }
type Column struct { ID string; Type string }
type Ref struct { Member string; Symbol string }
type ColumnRef struct { Table Ref; Column string }
type Value struct { Kind string; Set bool; Int64 int64 }
type Predicate struct { Kind string; Left ColumnRef; Value Value }
type Projection struct { Aggregate string; Column string; Alias string }
type ResultField struct { ID string; Source string; Type string }
type Query struct { ID string; Operation string; Table Ref; Projection []Projection; Results []ResultField; Having Predicate }
`
	source := `package model
import "github.com/plystra/data/declaration"
//plystra:data records.member/v1
var Records = declaration.Member[declaration.NoAccess]{Namespace: "records",
 Tables: []declaration.Table{{ID: "records", Columns: []declaration.Column{{ID: "id", Type: "int64"}}}},
 Queries: []declaration.Query{{ID: "empty", Operation: "select", Table: declaration.Ref{Symbol: "records"},
  Projection: []declaration.Projection{{Aggregate: "count", Alias: "rows"}},
  Results: []declaration.ResultField{{ID: "rows", Source: "rows", Type: "int64"}},
  Having: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "rows"}, Value: declaration.Value{Kind: "int64", Set: true, Int64: 0}},
 }},
}`
	for _, test := range []struct{ name, from, to string }{
		{name: "valid"},
		{"ordinary output", `Aggregate: "count"`, `Column: "id"`},
		{"unprojected output", `Column: "rows"`, `Column: "id"`},
		{"wrong literal type", `Kind: "int64", Set: true, Int64: 0`, `Kind: "string", Set: true`},
		{"qualified output", `Column: "rows"`, `Table: declaration.Ref{Symbol: "records"}, Column: "rows"`},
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
				{ImportPath: "example.com/having/model", RootEligibility: analyzer.RootEligible, Files: []analyzer.SourceFile{{Path: "model.go", Content: []byte(modified)}}},
			}})
			if test.from == "" {
				if response.Status != protocol.StatusSucceeded || !response.Output.Valid || len(response.Output.Roots) != 1 || response.Output.Roots[0].Model.Queries[0].Having.Kind != "equal" {
					t.Fatalf("ungrouped HAVING rejected or lost: %#v", response.Diagnostics)
				}
				return
			}
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatal("invalid ungrouped HAVING accepted")
			}
		})
	}
}
