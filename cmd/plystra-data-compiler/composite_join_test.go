package main

import (
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/protocol"
)

func TestCompilerCommandValidatesCompositeJoin(t *testing.T) {
	declarations := `package declaration
type NoAccess struct{}
type Member[T any] struct { Namespace string; Tables []Table; Queries []Query }
type Table struct { ID string; Columns []Column }
type Column struct { ID string; Type string }
type Ref struct { Member string; Symbol string }
type ColumnRef struct { Table Ref; Column string }
type JoinCondition struct { Left ColumnRef; Right ColumnRef }
type Join struct { Kind string; Table Ref; On JoinCondition; And []JoinCondition }
type Query struct { ID string; Operation string; Table Ref; Joins []Join }
`
	source := `package model
import "github.com/plystra/data/declaration"
//plystra:data records.member/v1
var Records = declaration.Member[declaration.NoAccess]{Namespace: "records",
 Tables: []declaration.Table{
  {ID: "records", Columns: []declaration.Column{{ID: "id", Type: "int64"}, {ID: "tenant", Type: "string"}}},
  {ID: "labels", Columns: []declaration.Column{{ID: "id", Type: "int64"}, {ID: "tenant", Type: "string"}}},
 },
 Queries: []declaration.Query{{ID: "list", Operation: "select", Table: declaration.Ref{Symbol: "records"},
  Joins: []declaration.Join{{Kind: "left", Table: declaration.Ref{Symbol: "labels"},
   On: declaration.JoinCondition{Left: declaration.ColumnRef{Table: declaration.Ref{Symbol: "records"}, Column: "id"}, Right: declaration.ColumnRef{Table: declaration.Ref{Symbol: "labels"}, Column: "id"}},
   And: []declaration.JoinCondition{{Left: declaration.ColumnRef{Table: declaration.Ref{Symbol: "records"}, Column: "tenant"}, Right: declaration.ColumnRef{Table: declaration.Ref{Symbol: "labels"}, Column: "tenant"}}},
  }},
 }},
}`
	for _, test := range []struct{ name, from, to string }{
		{name: "valid"},
		{"unknown left", `Symbol: "records"}, Column: "tenant"`, `Symbol: "future"}, Column: "tenant"`},
		{"wrong right table", `Symbol: "labels"}, Column: "tenant"`, `Symbol: "records"}, Column: "tenant"`},
		{"wrong scalar", `Symbol: "labels"}, Column: "tenant"`, `Symbol: "labels"}, Column: "id"`},
		{"missing right column", `Symbol: "labels"}, Column: "tenant"`, `Symbol: "labels"}, Column: "absent"`},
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
				{ImportPath: "example.com/composite/model", RootEligibility: analyzer.RootEligible, Files: []analyzer.SourceFile{{Path: "model.go", Content: []byte(modified)}}},
			}})
			if test.from == "" {
				if response.Status != protocol.StatusSucceeded || !response.Output.Valid || len(response.Output.Roots) != 1 {
					t.Fatalf("valid composite join rejected: %#v", response.Diagnostics)
				}
				join := response.Output.Roots[0].Model.Queries[0].Joins[0]
				if len(join.And) != 1 || join.And[0].Right.Column != "tenant" {
					t.Fatal("compiler frame lost additional join condition")
				}
				return
			}
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatal("invalid composite join accepted")
			}
		})
	}
}
