package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/protocol"
)

func TestCompilerCommandValidatesStaticTextDefault(t *testing.T) {
	declarationSource := `package declaration
type NoAccess struct{}
type Member[Access any] struct { Namespace string; Tables []Table }
type Table struct { ID string; Columns []Column }
type Column struct { ID string; Type ScalarType; Default Value }
type ScalarType string
type Value struct { Kind ScalarType; Set bool; String string }
`
	for _, text := range []string{"O'Reilly\\path", "before\x00after"} {
		t.Run(fmt.Sprintf("%q", text), func(t *testing.T) {
			modelSource := fmt.Sprintf(`package model
import "github.com/plystra/data/declaration"
//plystra:data text.records/v1
var Records = declaration.Member[declaration.NoAccess]{Namespace:"texts",Tables:[]declaration.Table{{ID:"records",Columns:[]declaration.Column{{ID:"value",Type:"string",Default:declaration.Value{Kind:"string",Set:true,String:%q}}}}}}
`, text)
			response := runAnalyzeSnapshot(t, analyzer.Snapshot{Packages: []analyzer.Package{
				{ImportPath: "github.com/plystra/data/declaration", RootEligibility: analyzer.RootSupport, Files: []analyzer.SourceFile{{Path: "declaration/member.go", Content: []byte(declarationSource)}}},
				{ImportPath: "example.com/app/model", RootEligibility: analyzer.RootEligible, Files: []analyzer.SourceFile{{Path: "model/member.go", Content: []byte(modelSource)}}},
			}})
			if strings.ContainsRune(text, 0) {
				if response.Status != protocol.StatusRejected || response.Output.Valid || len(response.Diagnostics) != 1 || response.Diagnostics[0].Code != analyzer.CodeInvalidRootShape || response.Diagnostics[0].MemberID != "text.records/v1" || response.Diagnostics[0].Span.StartLine == 0 {
					t.Fatalf("NUL text reached accepted compiler analysis: %#v", response)
				}
			} else if response.Status != protocol.StatusSucceeded || len(response.Output.Roots) != 1 || response.Output.Roots[0].Model.Tables[0].Columns[0].Default.String != text {
				t.Fatalf("valid static text changed: %#v", response)
			}
		})
	}
}
