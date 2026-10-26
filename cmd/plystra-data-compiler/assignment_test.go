package main

import (
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/protocol"
)

func TestCompilerCommandValidatesLocalAssignmentTargets(t *testing.T) {
	declarations := `package declaration
type NoAccess struct{}
type Member[T any] struct { Namespace string; Tables []Table; Queries []Query }
type Table struct { ID string; Columns []Column }
type Column struct { ID string; Type string; Nullable bool }
type Ref struct { Member string; Symbol string }
type ColumnRef struct { Table Ref; Column string }
type Value struct { Kind string; Set bool; String string; Int64 int64 }
type Predicate struct { Kind string; Left ColumnRef; Value Value }
type PrefixReplacement struct { Prefix Value; With Value }
type Assignment struct { Column string; Value Value; SetNull bool; Increment bool; ReplacePrefix PrefixReplacement }
type Query struct { ID string; Operation string; Table Ref; Assignments []Assignment; Predicate Predicate }
`
	source := `package model
import "github.com/plystra/data/declaration"
//plystra:data records.member/v1
var Records = declaration.Member[declaration.NoAccess]{Namespace: "records",
 Tables: []declaration.Table{{ID: "entries", Columns: []declaration.Column{
  {ID: "id", Type: "int64"}, {ID: "note", Type: "string", Nullable: true}, {ID: "revision", Type: "int64"}, {ID: "path", Type: "string"},
 }}},
 Queries: []declaration.Query{
  {ID: "write", Operation: "update", Table: declaration.Ref{Symbol: "entries"},
   Assignments: []declaration.Assignment{
    {Column: "note", Value: declaration.Value{Kind: "string", Set: true, String: "updated"}},
    {Column: "revision", Increment: true},
    {Column: "path", ReplacePrefix: declaration.PrefixReplacement{Prefix: declaration.Value{Kind: "string", Set: true, String: "a"}, With: declaration.Value{Kind: "string", Set: true, String: "b"}}},
   },
   Predicate: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Kind: "int64", Set: true, Int64: 1}},
  },
  {ID: "clear", Operation: "update", Table: declaration.Ref{Symbol: "entries"},
   Assignments: []declaration.Assignment{{Column: "note", SetNull: true}},
   Predicate: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Kind: "int64", Set: true, Int64: 1}},
  },
 },
}
func init() { panic("declaration initialization must not execute") }
`
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{name: "valid"},
		{"literal scalar", `Value{Kind: "string", Set: true, String: "updated"}`, `Value{Kind: "int64", Set: true, Int64: 1}`, analyzer.CodeTypeCheck},
		{"required NULL", `Column: "note", SetNull: true`, `Column: "id", SetNull: true`, analyzer.CodeTypeCheck},
		{"nullable increment", `{ID: "revision", Type: "int64"}`, `{ID: "revision", Type: "int64", Nullable: true}`, analyzer.CodeTypeCheck},
		{"increment scalar", `Column: "revision", Increment: true`, `Column: "id", Increment: true`, ""},
		{"wrong increment scalar", `{ID: "revision", Type: "int64"}`, `{ID: "revision", Type: "string"}`, analyzer.CodeTypeCheck},
		{"prefix scalar", `Column: "path", ReplacePrefix:`, `Column: "id", ReplacePrefix:`, analyzer.CodeTypeCheck},
		{"missing ordinary column", `Column: "note", Value:`, `Column: "missing", Value:`, analyzer.CodeUnresolvedReference},
		{"missing NULL column", `Column: "note", SetNull: true`, `Column: "missing", SetNull: true`, analyzer.CodeUnresolvedReference},
		{"missing increment column", `Column: "revision", Increment: true`, `Column: "missing", Increment: true`, analyzer.CodeUnresolvedReference},
		{"missing prefix column", `Column: "path", ReplacePrefix:`, `Column: "missing", ReplacePrefix:`, analyzer.CodeUnresolvedReference},
		{"mixed NULL", `SetNull: true`, `SetNull: true, Value: declaration.Value{Kind: "string", Set: true}`, analyzer.CodeInvalidRootShape},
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
				{ImportPath: "example.com/records/model", RootEligibility: analyzer.RootEligible, Files: []analyzer.SourceFile{{Path: "model.go", Content: []byte(modified)}}},
			}})
			if test.code == "" {
				if response.Status != protocol.StatusSucceeded || !response.Output.Valid || len(response.Output.Roots) != 1 {
					t.Fatalf("valid local assignments rejected: %#v", response.Diagnostics)
				}
				return
			}
			if response.Status != protocol.StatusRejected || response.Output.Valid || len(response.Output.Roots) != 0 || len(response.Diagnostics) != 1 || response.Diagnostics[0].Code != test.code || response.Diagnostics[0].MemberID != "records.member/v1" {
				t.Fatalf("local assignment lost its bounded rejection: %#v", response)
			}
		})
	}
}
