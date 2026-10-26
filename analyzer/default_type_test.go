package analyzer_test

import (
	"fmt"
	"testing"

	"github.com/plystra/data/analyzer"
)

func TestAnalyzeValidatesDefaultScalarTypes(t *testing.T) {
	for _, literal := range []struct{ kind, payload string }{
		{"bool", "Bool:false"}, {"bytes", `Bytes:""`}, {"float64", "Float64:0"}, {"int64", "Int64:0"},
		{"uint64", "Uint64:0"}, {"string", `String:""`}, {"uuid", `String:"00000000-0000-0000-0000-000000000000"`}, {"timestamp", `String:"0001-01-01T00:00:00Z"`},
	} {
		for _, columnKind := range []string{literal.kind, "int64", "string"} {
			source := fmt.Sprintf(`package model
import "github.com/plystra/data/declaration"
//plystra:data defaults.records/v1
var Records=declaration.Member[declaration.NoAccess]{Namespace:"defaults",Tables:[]declaration.Table{{ID:"records",Columns:[]declaration.Column{{ID:"value",Type:%q,Default:declaration.Value{Kind:%q,Set:true,%s}}}}}}
`, columnKind, literal.kind, literal.payload)
			result, err := analyzer.Analyze(sourceSnapshot(source))
			valid := columnKind == literal.kind
			if err != nil || result.Valid != valid {
				t.Fatalf("default type %s/%s analysis: %v, %v", columnKind, literal.kind, result.Diagnostics, err)
			}
			if valid {
				if len(result.Roots) != 1 || len(result.Diagnostics) != 0 {
					t.Fatalf("matching default rejected: %#v", result)
				}
			} else if len(result.Roots) != 0 || len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != analyzer.CodeTypeCheck || result.Diagnostics[0].MemberID != "defaults.records/v1" || result.Diagnostics[0].Span.StartLine == 0 {
				t.Fatalf("mismatched default lost type/source diagnostic: %#v", result)
			}
		}
	}
}
