package analyzer_test

import (
	"fmt"
	"testing"

	"github.com/plystra/data/analyzer"
)

func TestAnalyzeRejectsNullablePrimaryKeys(t *testing.T) {
	for _, nullable := range []bool{false, true} {
		source := fmt.Sprintf(`package model
import "github.com/plystra/data/declaration"
//plystra:data keys.records/v1
var Records=declaration.Member[declaration.NoAccess]{Namespace:"keys",Tables:[]declaration.Table{{ID:"records",Columns:[]declaration.Column{{ID:"id",Type:"int64",Nullable:%t}},Constraints:[]declaration.Constraint{{ID:"records-key",Kind:"primary-key",Columns:[]string{"id"}}}}}}
`, nullable)
		result, err := analyzer.Analyze(sourceSnapshot(source))
		if err != nil || result.Valid == nullable {
			t.Fatalf("primary-key analysis: %v, %v", result.Diagnostics, err)
		}
		if nullable && (len(result.Roots) != 0 || len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != analyzer.CodeInvalidRootShape || result.Diagnostics[0].MemberID != "keys.records/v1" || result.Diagnostics[0].Span.StartLine == 0) {
			t.Fatalf("nullable key lost rejection or source identity: %#v", result)
		}
		if !nullable && (len(result.Roots) != 1 || len(result.Diagnostics) != 0) {
			t.Fatalf("required key rejected: %#v", result)
		}
	}
}
