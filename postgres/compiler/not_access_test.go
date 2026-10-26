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

func TestGeneratedNotBuildsFromSource(t *testing.T) {
	directory, analysis, response := analyzeNot(t, "", "")
	request := notEmitRequest(t, analysis, response)
	emitted := emitAggregateAccess(t, request)
	if repeated := emitAggregateAccess(t, request); !reflect.DeepEqual(emitted, repeated) {
		t.Fatal("NOT emission changed on repetition")
	}
	queries := 0
	for _, artifact := range emitted.Output.Artifacts {
		if artifact.Query != nil {
			queries++
			if !strings.Contains(string(artifact.Bytes), "(NOT (") {
				t.Fatalf("NOT SQL missing: %s", artifact.Bytes)
			}
		}
	}
	if queries != 12 {
		t.Fatalf("query artifacts = %d, want 12", queries)
	}
	writeAggregateArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")
}

func TestGeneratedNotRejectsInvalidSource(t *testing.T) {
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{"direct operand", `Kind: declaration.PredicateNot, Items:`, `Kind: declaration.PredicateNot, Left: declaration.ColumnRef{Column: "path"}, Items:`, analyzer.CodeInvalidRootShape},
		{"empty child", `Kind: "contains", Left: declaration.ColumnRef{Column: "path"}, Value: declaration.Value{Kind: "string", Set: true, Parameter: "needle"}`, ``, analyzer.CodeInvalidRootShape},
		{"empty and operand", `Kind: "contains", Left: declaration.ColumnRef{Column: "path"}, Value: declaration.Value{Kind: "string", Set: true, Parameter: "needle"}`, `Kind: "and", Items: []declaration.Predicate{{}, {Kind: "contains", Left: declaration.ColumnRef{Column: "path"}, Value: declaration.Value{Kind: "string", Set: true, Parameter: "needle"}}}`, analyzer.CodeInvalidRootShape},
		{"empty or operand", `Kind: "contains", Left: declaration.ColumnRef{Column: "path"}, Value: declaration.Value{Kind: "string", Set: true, Parameter: "needle"}`, `Kind: "or", Items: []declaration.Predicate{{}, {Kind: "contains", Left: declaration.ColumnRef{Column: "path"}, Value: declaration.Value{Kind: "string", Set: true, Parameter: "needle"}}}`, analyzer.CodeInvalidRootShape},
		{"nested wrong column", `Column: "path"}, Value:`, `Column: "id"}, Value:`, analyzer.CodeTypeCheck},
		{"nested wrong joined column", `Column: "label"}, Value:`, `Column: "node-id"}, Value:`, analyzer.CodeTypeCheck},
		{"nested unknown table", `Column: "path"}, Value:`, `Table: declaration.Ref{Symbol: "missing"}, Column: "path"}, Value:`, analyzer.CodeUnresolvedReference},
		{"wrong request type", `Needle string`, `Needle int64`, analyzer.CodeAccessContractMismatch},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, analysis, response := analyzeNot(t, test.from, test.to)
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatal("invalid NOT source accepted")
			}
			found := false
			for _, diagnostic := range response.Diagnostics {
				found = found || diagnostic.Code == test.code
			}
			if !found {
				t.Fatalf("missing %s diagnostic: %#v", test.code, response.Diagnostics)
			}
			assignments, resources := notAssignments()
			request, err := project.PrepareEmitRequest("example.com/notfixture", analysis, response, assignments, resources)
			var rejected *project.EmitAnalysisError
			if !errors.As(err, &rejected) || request.Schema != "" {
				t.Fatalf("invalid NOT source reached emission: %s, %v", request.Schema, err)
			}
		})
	}
}

func analyzeNot(t *testing.T, from, to string) (string, protocol.AnalyzeRequest, protocol.AnalyzeResponse) {
	t.Helper()
	return analyzeImportedQueryFixture(t, "predicate-not", "example.com/notfixture", from, to)
}

func notAssignments() ([]project.Assignment, project.ConfiguredResources) {
	assignments, resources := textPrefixAssignments()
	resources.ModulePath = "example.com/notfixture"
	resources.Instances[0].Provider = "example.com/notfixture/dataaccess.New"
	return assignments, resources
}

func notEmitRequest(t *testing.T, analysis protocol.AnalyzeRequest, response protocol.AnalyzeResponse) protocol.EmitRequest {
	t.Helper()
	assignments, resources := notAssignments()
	request, err := project.PrepareEmitRequest("example.com/notfixture", analysis, response, assignments, resources)
	if err != nil {
		t.Fatal(err)
	}
	return request
}
