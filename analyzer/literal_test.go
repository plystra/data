package analyzer_test

import (
	"fmt"
	"testing"

	"github.com/plystra/data/analyzer"
)

func TestAnalyzeClosedStaticLiteralPayloads(t *testing.T) {
	for _, value := range []struct{ kind, payload, extra string }{
		{"bool", "Bool:false", "Int64:7"}, {"bytes", `Bytes:"0027ff"`, `String:"ignored"`},
		{"float64", "Float64:1.5", "Uint64:7"}, {"int64", "Int64:7", `String:"ignored"`},
		{"uint64", "Uint64:7", "Bool:true"}, {"string", `String:"text"`, `Bytes:"00"`},
	} {
		for _, location := range []string{"default", "assignment", "predicate"} {
			for _, valid := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/valid=%t", value.kind, location, valid), func(t *testing.T) {
					payload := value.payload
					if !valid {
						payload += "," + value.extra
					}
					literal := fmt.Sprintf(`declaration.Value{Kind:%q,Set:true,%s}`, value.kind, payload)
					column, query := "", ""
					switch location {
					case "default":
						column = ",Default:" + literal
					case "assignment":
						query = `,Queries:[]declaration.Query{{ID:"write",Operation:"insert",Table:declaration.Ref{Symbol:"records"},Assignments:[]declaration.Assignment{{Column:"value",Value:` + literal + `}}}}`
					case "predicate":
						query = `,Queries:[]declaration.Query{{ID:"read",Operation:"select",Table:declaration.Ref{Symbol:"records"},Predicate:declaration.Predicate{Kind:"equal",Left:declaration.ColumnRef{Column:"value"},Value:` + literal + `}}}`
					}
					source := fmt.Sprintf("package model\nimport \"github.com/plystra/data/declaration\"\n//plystra:data literals.records/v1\nvar Records=declaration.Member[declaration.NoAccess]{Namespace:\"literals\",Tables:[]declaration.Table{{ID:\"records\",Columns:[]declaration.Column{{ID:\"value\",Type:%q%s}}}}%s}\n", value.kind, column, query)
					result, err := analyzer.Analyze(sourceSnapshot(source))
					if err != nil || result.Valid != valid {
						t.Fatalf("literal analysis: %v, %v", result.Diagnostics, err)
					}
					if !valid && (len(result.Roots) != 0 || len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != analyzer.CodeInvalidRootShape || result.Diagnostics[0].MemberID != "literals.records/v1" || result.Diagnostics[0].Span.StartLine == 0) {
						t.Fatalf("malformed literal lost rejection or source context: %#v", result)
					}
				})
			}
		}
	}
}
