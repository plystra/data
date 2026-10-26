package main

import (
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/protocol"
)

func TestCompilerCommandValidatesParameterOffset(t *testing.T) {
	declarations := `package declaration
type NoAccess struct{}
type Member[T any] struct { Namespace string; Tables []Table; Queries []Query }
type Table struct { ID string; Columns []Column }
type Column struct { ID string; Type string }
type Ref struct { Member string; Symbol string }
type Parameter struct { ID string; Type string }
type Query struct { ID string; Operation string; Table Ref; Parameters []Parameter; Offset uint64; HasOffset bool; OffsetParameter string }
`
	source := `package model
import "github.com/plystra/data/declaration"
//plystra:data pages.member/v1
var Pages=declaration.Member[declaration.NoAccess]{Namespace:"pages",
 Tables:[]declaration.Table{{ID:"records",Columns:[]declaration.Column{{ID:"id",Type:"int64"}}}},
 Queries:[]declaration.Query{{ID:"list",Operation:"select",Table:declaration.Ref{Symbol:"records"},Parameters:[]declaration.Parameter{{ID:"skip",Type:"int64"}},OffsetParameter:"skip"}},
}`
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{name: "valid"},
		{"missing parameter", `OffsetParameter:"skip"`, `OffsetParameter:"missing"`, analyzer.CodeInvalidRootShape},
		{"unsigned parameter", `ID:"skip",Type:"int64"`, `ID:"skip",Type:"uint64"`, analyzer.CodeInvalidRootShape},
		{"literal zero", `OffsetParameter:"skip"`, `HasOffset:true,OffsetParameter:"skip"`, analyzer.CodeInvalidRootShape},
		{"literal value", `OffsetParameter:"skip"`, `Offset:1,OffsetParameter:"skip"`, analyzer.CodeInvalidRootShape},
		{"field type", `OffsetParameter:"skip"`, `OffsetParameter:true`, analyzer.CodeTypeCheck},
	} {
		t.Run(test.name, func(t *testing.T) {
			modified := source
			if test.from != "" {
				modified = strings.ReplaceAll(source, test.from, test.to)
				if modified == source {
					t.Fatal("offset source mutation did not apply")
				}
			}
			response := runAnalyzeSnapshot(t, analyzer.Snapshot{Packages: []analyzer.Package{
				{ImportPath: "github.com/plystra/data/declaration", RootEligibility: analyzer.RootSupport, Files: []analyzer.SourceFile{{Path: "declaration.go", Content: []byte(declarations)}}},
				{ImportPath: "example.com/pages/model", RootEligibility: analyzer.RootEligible, Files: []analyzer.SourceFile{{Path: "model.go", Content: []byte(modified)}}},
			}})
			if test.code == "" {
				if response.Status != protocol.StatusSucceeded || !response.Output.Valid || len(response.Output.Roots) != 1 || response.Output.Roots[0].Model.Queries[0].OffsetParameter != "skip" {
					t.Fatalf("offset intent rejected or lost: %#v", response.Diagnostics)
				}
				return
			}
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatal("invalid offset accepted")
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
