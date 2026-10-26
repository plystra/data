package compiler_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/project"
	"github.com/plystra/data/protocol"
)

func TestGeneratedTextContainsBuildsFromSource(t *testing.T) {
	directory, analysis, response := analyzeTextContains(t, "", "")
	emitted := emitAggregateAccess(t, textContainsEmitRequest(t, analysis, response))
	if repeated := emitAggregateAccess(t, textContainsEmitRequest(t, analysis, response)); !reflect.DeepEqual(emitted, repeated) {
		t.Fatal("substring emission changed on repetition")
	}
	queries := 0
	for _, artifact := range emitted.Output.Artifacts {
		if artifact.Query == nil {
			continue
		}
		queries++
		if !strings.Contains(string(artifact.Bytes), "pg_catalog.strpos(") || !strings.Contains(string(artifact.Bytes), ") > 0)") {
			t.Fatalf("substring SQL missing: %s", artifact.Bytes)
		}
	}
	if queries != 6 {
		t.Fatalf("query artifacts = %d, want 6", queries)
	}
	writeAggregateArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")
}

func TestGeneratedTextContainsRejectsInvalidSource(t *testing.T) {
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{"wrong column", `Column: "path"}, Value:`, `Column: "id"}, Value:`, analyzer.CodeTypeCheck},
		{"wrong joined column", `Column: "label"}, Value:`, `Column: "node-id"}, Value:`, analyzer.CodeTypeCheck},
		{"right operand", `Kind: declaration.PredicateContains, Left:`, `Kind: declaration.PredicateContains, Right: declaration.ColumnRef{Column: "path"}, Left:`, analyzer.CodeInvalidRootShape},
		{"missing value", `Kind: "string", Set: true, Parameter: "needle"`, `Kind: "string", Parameter: "needle"`, analyzer.CodeInvalidRootShape},
		{"wrong Go request", `Needle string`, `Needle int64`, analyzer.CodeAccessContractMismatch},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, analysis, response := analyzeTextContains(t, test.from, test.to)
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatalf("invalid substring accepted: %#v", response.Diagnostics)
			}
			found := false
			for _, diagnostic := range response.Diagnostics {
				found = found || diagnostic.Code == test.code
			}
			if !found {
				t.Fatalf("missing %s diagnostic: %#v", test.code, response.Diagnostics)
			}
			assignments, resources := textContainsAssignments()
			request, err := project.PrepareEmitRequest("example.com/containsfixture", analysis, response, assignments, resources)
			var rejected *project.EmitAnalysisError
			if !errors.As(err, &rejected) || request.Schema != "" {
				t.Fatalf("invalid source reached emission: %s, %v", request.Schema, err)
			}
		})
	}
}

func analyzeTextContains(t *testing.T, from, to string) (string, protocol.AnalyzeRequest, protocol.AnalyzeResponse) {
	t.Helper()
	return analyzeImportedQueryFixture(t, "text-contains", "example.com/containsfixture", from, to)
}

func textContainsAssignments() ([]project.Assignment, project.ConfiguredResources) {
	assignments, resources := textPrefixAssignments()
	resources.ModulePath = "example.com/containsfixture"
	resources.Instances[0].Provider = "example.com/containsfixture/dataaccess.New"
	return assignments, resources
}

func textContainsEmitRequest(t *testing.T, analysis protocol.AnalyzeRequest, response protocol.AnalyzeResponse) protocol.EmitRequest {
	t.Helper()
	assignments, resources := textContainsAssignments()
	request, err := project.PrepareEmitRequest("example.com/containsfixture", analysis, response, assignments, resources)
	if err != nil {
		t.Fatal(err)
	}
	return request
}
