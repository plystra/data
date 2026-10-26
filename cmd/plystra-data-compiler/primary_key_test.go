package main

import (
	"fmt"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/protocol"
)

func TestCompilerCommandRejectsNullablePrimaryKeys(t *testing.T) {
	const declarationSource = `package declaration
type NoAccess struct{}
type Member[Access any] struct { Namespace string; Tables []Table }
type Table struct { ID string; Columns []Column; Constraints []Constraint }
type Column struct { ID string; Type string; Nullable bool }
type Constraint struct { ID string; Kind string; Columns []string }
`
	for _, nullable := range []bool{false, true} {
		source := fmt.Sprintf(`package model
import "github.com/plystra/data/declaration"
//plystra:data keys.records/v1
var Records=declaration.Member[declaration.NoAccess]{Namespace:"keys",Tables:[]declaration.Table{{ID:"records",Columns:[]declaration.Column{{ID:"id",Type:"int64",Nullable:%t}},Constraints:[]declaration.Constraint{{ID:"records-key",Kind:"primary-key",Columns:[]string{"id"}}}}}}
func init(){panic("authored initialization must not execute")}
`, nullable)
		response := runAnalyzeSnapshot(t, analyzer.Snapshot{Packages: []analyzer.Package{
			{ImportPath: "github.com/plystra/data/declaration", RootEligibility: analyzer.RootSupport, Files: []analyzer.SourceFile{{Path: "declaration/member.go", Content: []byte(declarationSource)}}},
			{ImportPath: "example.com/app/model", RootEligibility: analyzer.RootEligible, Files: []analyzer.SourceFile{{Path: "model/member.go", Content: []byte(source)}}},
		}})
		if !nullable {
			if response.Status != protocol.StatusSucceeded || len(response.Output.Roots) != 1 || len(response.Diagnostics) != 0 {
				t.Fatalf("required primary key rejected: %v", response.Diagnostics)
			}
		} else if response.Status != protocol.StatusRejected || response.Output.Valid || len(response.Output.Roots) != 0 || len(response.Diagnostics) != 1 || response.Diagnostics[0].Code != analyzer.CodeInvalidRootShape || response.Diagnostics[0].MemberID != "keys.records/v1" || response.Diagnostics[0].Span.StartLine == 0 {
			t.Fatalf("nullable primary key reached accepted analysis: %v", response.Diagnostics)
		}
	}
}
