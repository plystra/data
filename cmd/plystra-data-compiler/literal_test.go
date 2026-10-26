package main

import (
	"fmt"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/protocol"
)

func TestCompilerCommandValidatesClosedLiteralPayload(t *testing.T) {
	declarationSource := `package declaration
type NoAccess struct{}
type Member[Access any] struct { Namespace string; Tables []Table }
type Table struct { ID string; Columns []Column }
type Column struct { ID string; Type ScalarType; Default Value }
type ScalarType string
type Value struct { Kind ScalarType; Set bool; String string; Int64 int64 }
`
	for _, extra := range []string{"", `,String:"ignored"`} {
		t.Run(extra, func(t *testing.T) {
			source := fmt.Sprintf(`package model
import "github.com/plystra/data/declaration"
//plystra:data literals.records/v1
var Records=declaration.Member[declaration.NoAccess]{Namespace:"literals",Tables:[]declaration.Table{{ID:"records",Columns:[]declaration.Column{{ID:"value",Type:"int64",Default:declaration.Value{Kind:"int64",Set:true,Int64:7%s}}}}}}
func init(){panic("authored initialization must not execute")}
`, extra)
			response := runAnalyzeSnapshot(t, analyzer.Snapshot{Packages: []analyzer.Package{
				{ImportPath: "github.com/plystra/data/declaration", RootEligibility: analyzer.RootSupport, Files: []analyzer.SourceFile{{Path: "declaration/member.go", Content: []byte(declarationSource)}}},
				{ImportPath: "example.com/app/model", RootEligibility: analyzer.RootEligible, Files: []analyzer.SourceFile{{Path: "model/member.go", Content: []byte(source)}}},
			}})
			if extra == "" {
				if response.Status != protocol.StatusSucceeded || len(response.Output.Roots) != 1 || response.Output.Roots[0].Model.Tables[0].Columns[0].Default.Int64 != 7 {
					t.Fatalf("valid literal rejected: %v", response.Diagnostics)
				}
			} else if response.Status != protocol.StatusRejected || response.Output.Valid || len(response.Diagnostics) != 1 || response.Diagnostics[0].Code != analyzer.CodeInvalidRootShape || response.Diagnostics[0].MemberID != "literals.records/v1" || response.Diagnostics[0].Span.StartLine == 0 {
				t.Fatalf("mixed payload reached accepted analysis: %v", response.Diagnostics)
			}
		})
	}
}

func TestCompilerCommandValidatesDefaultScalarTypes(t *testing.T) {
	const declarationSource = `package declaration
type NoAccess struct{}
type Member[Access any] struct { Namespace string; Tables []Table }
type Table struct { ID string; Columns []Column }
type Column struct { ID string; Type string; Default Value }
type Value struct { Kind string; Set bool; Int64 int64 }
`
	for _, kind := range []string{"int64", "string"} {
		source := fmt.Sprintf(`package model
import "github.com/plystra/data/declaration"
//plystra:data defaults.records/v1
var Records=declaration.Member[declaration.NoAccess]{Namespace:"defaults",Tables:[]declaration.Table{{ID:"records",Columns:[]declaration.Column{{ID:"value",Type:%q,Default:declaration.Value{Kind:"int64",Set:true,Int64:0}}}}}}
func init(){panic("authored initialization must not execute")}
`, kind)
		response := runAnalyzeSnapshot(t, analyzer.Snapshot{Packages: []analyzer.Package{
			{ImportPath: "github.com/plystra/data/declaration", RootEligibility: analyzer.RootSupport, Files: []analyzer.SourceFile{{Path: "declaration/member.go", Content: []byte(declarationSource)}}},
			{ImportPath: "example.com/app/model", RootEligibility: analyzer.RootEligible, Files: []analyzer.SourceFile{{Path: "model/member.go", Content: []byte(source)}}},
		}})
		if kind == "int64" {
			if response.Status != protocol.StatusSucceeded || len(response.Output.Roots) != 1 || len(response.Diagnostics) != 0 {
				t.Fatalf("matching default rejected: %v", response.Diagnostics)
			}
		} else if response.Status != protocol.StatusRejected || response.Output.Valid || len(response.Output.Roots) != 0 || len(response.Diagnostics) != 1 || response.Diagnostics[0].Code != analyzer.CodeTypeCheck || response.Diagnostics[0].MemberID != "defaults.records/v1" || response.Diagnostics[0].Span.StartLine == 0 {
			t.Fatalf("mismatched default reached accepted analysis: %v", response.Diagnostics)
		}
	}
}
