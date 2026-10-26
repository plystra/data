package main

import (
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/protocol"
)

func TestCompilerCommandValidatesNullAssignments(t *testing.T) {
	declarations := `package declaration
type NoAccess struct{}
type Member[T any] struct { Namespace string; Tables []Table; Queries []Query }
type Table struct { ID string; Columns []Column }
type Column struct { ID string; Type string; Nullable bool }
type Ref struct { Member string; Symbol string }
type ColumnRef struct { Table Ref; Column string }
type Value struct { Kind string; Set bool; Int64 int64 }
type Predicate struct { Kind string; Left ColumnRef; Value Value }
type Assignment struct { Column string; Value Value; SetNull bool; Increment bool }
type Query struct { ID string; Operation string; Table Ref; Assignments []Assignment; Predicate Predicate }
`
	source := `package model
import "github.com/plystra/data/declaration"
//plystra:data nullable.records/v1
var Nullable = declaration.Member[declaration.NoAccess]{Namespace: "nullable",
 Tables: []declaration.Table{{ID: "records", Columns: []declaration.Column{{ID: "id", Type: "int64"}, {ID: "label", Type: "string", Nullable: true}}}},
 Queries: []declaration.Query{{ID: "clear", Operation: "update", Table: declaration.Ref{Symbol: "records"},
  Assignments: []declaration.Assignment{{Column: "label", SetNull: true}},
  Predicate: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Kind: "int64", Set: true, Int64: 1}},
 }},
}`
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{name: "valid"},
		{"required target", `Column: "label", SetNull: true`, `Column: "id", SetNull: true`, analyzer.CodeTypeCheck},
		{"missing value", `SetNull: true`, `SetNull: false`, analyzer.CodeInvalidRootShape},
		{"mixed value", `SetNull: true`, `SetNull: true, Value: declaration.Value{Kind: "string", Set: true}`, analyzer.CodeInvalidRootShape},
		{"mixed increment", `SetNull: true`, `SetNull: true, Increment: true`, analyzer.CodeInvalidRootShape},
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
				{ImportPath: "example.com/nullable/model", RootEligibility: analyzer.RootEligible, Files: []analyzer.SourceFile{{Path: "model.go", Content: []byte(modified)}}},
			}})
			if test.from == "" {
				if response.Status != protocol.StatusSucceeded || !response.Output.Valid || len(response.Output.Roots) != 1 || !response.Output.Roots[0].Model.Queries[0].Assignments[0].SetNull {
					t.Fatalf("valid NULL assignment rejected or lost: %#v", response.Diagnostics)
				}
				return
			}
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatal("invalid NULL assignment accepted")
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
