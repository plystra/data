package analyzer_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
)

func TestAnalyzeForeignKeyColumnTypesAndArity(t *testing.T) {
	for _, imported := range []bool{false, true} {
		for _, test := range []struct {
			name, sourceType, targetType, references string
			valid                                    bool
		}{
			{"matching", "int64", "int64", `"id"`, true},
			{"different scalar", "bool", "int64", `"id"`, false},
			{"numeric conversion", "int64", "uint64", `"id"`, false},
			{"different arity", "int64", "int64", `"id", "other"`, false},
		} {
			t.Run(fmt.Sprintf("imported=%t/%s", imported, test.name), func(t *testing.T) {
				parent := fmt.Sprintf(`{ID:"parents",Columns:[]declaration.Column{{ID:"id",Type:%q},{ID:"other",Type:"int64"}},Constraints:[]declaration.Constraint{{ID:"parent-key",Kind:"primary-key",Columns:[]string{"id"}}}}`, test.targetType)
				child := fmt.Sprintf(`{ID:"children",Columns:[]declaration.Column{{ID:"id",Type:%q,Nullable:true}},Constraints:[]declaration.Constraint{{ID:"parent-ref",Kind:"foreign-key",Columns:[]string{"id"},ReferencedTable:declaration.Ref{Symbol:"parents"},ReferencedCols:[]string{%s}}}}`, test.sourceType, test.references)
				body := `package model
import "github.com/plystra/data/declaration"
//plystra:data children.data/v1
var Children = declaration.Member[declaration.NoAccess]{Namespace:"children",Tables:[]declaration.Table{` + child + "," + parent + `}}
`
				if imported {
					child = strings.Replace(child, `Ref{Symbol:"parents"}`, `Ref{Member:"parents.data/v1",Symbol:"parents"}`, 1)
					body = `package model
import "github.com/plystra/data/declaration"
//plystra:data children.data/v1
var Children = declaration.Member[declaration.NoAccess]{Namespace:"children",Imports:[]string{"parents.data/v1"},Tables:[]declaration.Table{` + child + `}}
//plystra:data parents.data/v1
var Parents = declaration.Member[declaration.NoAccess]{Namespace:"parents",Tables:[]declaration.Table{` + parent + `}}
`
				}
				result, err := analyzer.Analyze(sourceSnapshot(body))
				if err != nil || result.Valid != test.valid {
					t.Fatalf("foreign-key analysis: valid=%t, diagnostics=%v, %v", result.Valid, result.Diagnostics, err)
				}
				if test.valid {
					return
				}
				if len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != analyzer.CodeTypeCheck || result.Diagnostics[0].Symbol != "parent-ref" || result.Diagnostics[0].MemberID != "children.data/v1" || result.Diagnostics[0].Span.StartLine == 0 {
					t.Fatalf("missing actionable FK type diagnostic: %v", result.Diagnostics)
				}
			})
		}
	}
}

func TestAnalyzeForeignKeyPreservesColumnTypePairing(t *testing.T) {
	const body = `package model
import "github.com/plystra/data/declaration"
//plystra:data mixed.data/v1
var Mixed = declaration.Member[declaration.NoAccess]{Namespace:"mixed",Tables:[]declaration.Table{
 {ID:"parents",Columns:[]declaration.Column{{ID:"id",Type:"int64"},{ID:"label",Type:"string"}},Constraints:[]declaration.Constraint{{ID:"parent-key",Kind:"primary-key",Columns:[]string{"id","label"}}}},
 {ID:"children",Columns:[]declaration.Column{{ID:"parent-id",Type:"int64"},{ID:"parent-label",Type:"string"}},Constraints:[]declaration.Constraint{{ID:"parent-ref",Kind:"foreign-key",Columns:[]string{"parent-label","parent-id"},ReferencedTable:declaration.Ref{Symbol:"parents"},ReferencedCols:[]string{"label","id"}}}},
}}
`
	matched, err := analyzer.Analyze(sourceSnapshot(body))
	if err != nil || !matched.Valid {
		t.Fatalf("permuted mixed-type FK rejected: %v, %v", matched.Diagnostics, err)
	}
	mismatched, err := analyzer.Analyze(sourceSnapshot(strings.Replace(body, `ReferencedCols:[]string{"label","id"}`, `ReferencedCols:[]string{"id","label"}`, 1)))
	if err != nil || mismatched.Valid || len(mismatched.Diagnostics) != 2 {
		t.Fatalf("mixed-type FK pairing ignored: %v, %v", mismatched.Diagnostics, err)
	}
	for _, diagnostic := range mismatched.Diagnostics {
		if diagnostic.Code != analyzer.CodeTypeCheck {
			t.Fatalf("wrong pairing diagnostic: %v", diagnostic)
		}
	}
}
