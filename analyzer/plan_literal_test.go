package analyzer_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
)

func TestAnalyzePlanLiteralBindings(t *testing.T) {
	for _, test := range []struct{ kind, payload string }{
		{"bool", "Bool:false"}, {"bytes", `Bytes:"0027ff"`}, {"float64", "Float64:-1.25"},
		{"int64", "Int64:-17"}, {"uint64", "Uint64:18446744073709551615"}, {"string", `String:"' OR true; --"`},
		{"uuid", `String:"00112233-4455-6677-8899-AABBCCDDEEFF"`}, {"timestamp", `String:"2026-10-26T09:08:07.123456789+09:00"`},
	} {
		t.Run(test.kind, func(t *testing.T) {
			body := fmt.Sprintf(`package model
import "github.com/plystra/data/declaration"
//plystra:data literals.records/v1
var Records = declaration.Member[declaration.NoAccess]{Namespace:"literals",
Tables:[]declaration.Table{{ID:"records",Columns:[]declaration.Column{{ID:"value",Type:%q}}}},
Queries:[]declaration.Query{{ID:"read",Operation:"select",Table:declaration.Ref{Symbol:"records"},Parameters:[]declaration.Parameter{{ID:"value",Type:%q}},Predicate:declaration.Predicate{Kind:"equal",Left:declaration.ColumnRef{Column:"value"},Value:declaration.Value{Kind:%q,Set:true,Parameter:"value"}}}},
Plans:[]declaration.Plan{{ID:"read-plan",Statements:[]declaration.PlanStatement{{ID:"read",Query:declaration.Ref{Symbol:"read"},Cardinality:"many",Bindings:[]declaration.PlanBinding{{Parameter:"value",Value:declaration.Value{Kind:%q,Set:true,%s}}}}}}}}
`, test.kind, test.kind, test.kind, test.kind, test.payload)
			result, err := analyzer.Analyze(sourceSnapshot(body))
			if err != nil || !result.Valid || len(result.Roots) != 1 {
				t.Fatalf("literal source rejected: %v, %v", result.Diagnostics, err)
			}
			binding := result.Roots[0].Model.Plans[0].Statements[0].Bindings[0]
			if !binding.Value.Set || string(binding.Value.Kind) != test.kind || binding.FromParameter != "" || binding.FromResult != "" || binding.FromStatement != "" {
				t.Fatalf("literal lost in analysis: %#v", binding)
			}
			bad := strings.Replace(body, `Bindings:[]declaration.PlanBinding{{Parameter:"value",Value:`, `Bindings:[]declaration.PlanBinding{{Parameter:"value",FromParameter:"input",Value:`, 1)
			invalid, err := analyzer.Analyze(sourceSnapshot(bad))
			if err != nil || invalid.Valid || !hasCode(invalid, analyzer.CodeInvalidRootShape) {
				t.Fatalf("mixed literal source accepted: %v, %v", invalid.Diagnostics, err)
			}
		})
	}
}
