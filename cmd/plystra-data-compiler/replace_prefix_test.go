package main

import (
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/protocol"
)

func TestCompilerCommandValidatesPrefixReplacement(t *testing.T) {
	declarations := `package declaration
type NoAccess struct{}
type Member[T any] struct { Namespace string; Tables []Table; Queries []Query }
type Table struct { ID string; Columns []Column }
type Column struct { ID string; Type string }
type Ref struct { Member string; Symbol string }
type ColumnRef struct { Table Ref; Column string }
type Parameter struct { ID string; Type string }
type Value struct { Kind string; Set bool; Parameter string; Int64 int64 }
type Predicate struct { Kind string; Left ColumnRef; Value Value }
type PrefixReplacement struct { Prefix Value; With Value }
type Assignment struct { Column string; Value Value; Increment bool; ReplacePrefix PrefixReplacement }
type Query struct { ID string; Operation string; Table Ref; Parameters []Parameter; Assignments []Assignment; Predicate Predicate }
`
	source := `package model
import "github.com/plystra/data/declaration"
//plystra:data rewrite.member/v1
var Rewrite = declaration.Member[declaration.NoAccess]{Namespace: "rewrite",
 Tables: []declaration.Table{{ID: "nodes", Columns: []declaration.Column{{ID: "id", Type: "int64"}, {ID: "path", Type: "string"}}}},
 Queries: []declaration.Query{{ID: "rewrite", Operation: "update", Table: declaration.Ref{Symbol: "nodes"},
  Parameters: []declaration.Parameter{{ID: "prefix", Type: "string"}, {ID: "with", Type: "string"}},
  Assignments: []declaration.Assignment{{Column: "path", ReplacePrefix: declaration.PrefixReplacement{
   Prefix: declaration.Value{Kind: "string", Set: true, Parameter: "prefix"}, With: declaration.Value{Kind: "string", Set: true, Parameter: "with"},
  }}},
  Predicate: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Kind: "int64", Set: true, Int64: 1}},
 }},
}`
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{name: "valid"},
		{"non-text target", `Column: "path", ReplacePrefix:`, `Column: "id", ReplacePrefix:`, analyzer.CodeInvalidRootShape},
		{"missing operand", `Set: true, Parameter: "with"`, `Parameter: "with"`, analyzer.CodeInvalidRootShape},
		{"mixed increment", `Column: "path", ReplacePrefix:`, `Column: "path", Increment: true, ReplacePrefix:`, analyzer.CodeInvalidRootShape},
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
				{ImportPath: "example.com/rewrite/model", RootEligibility: analyzer.RootEligible, Files: []analyzer.SourceFile{{Path: "model.go", Content: []byte(modified)}}},
			}})
			if test.code == "" {
				if response.Status != protocol.StatusSucceeded || !response.Output.Valid || len(response.Output.Roots) != 1 || !response.Output.Roots[0].Model.Queries[0].Assignments[0].ReplacePrefix.With.Set {
					t.Fatalf("valid replacement rejected or lost: %#v", response.Diagnostics)
				}
				return
			}
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatal("invalid replacement accepted")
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
