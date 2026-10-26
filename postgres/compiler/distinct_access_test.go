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

func TestGeneratedDistinctBuildsFromSource(t *testing.T) {
	directory, analysis, response := analyzeImportedQueryFixture(t, "distinct-pages", "example.com/distinctfixture", "", "")
	request := distinctEmitRequest(t, analysis, response)
	emitted := emitAggregateAccess(t, request)
	if repeated := emitAggregateAccess(t, request); !reflect.DeepEqual(emitted, repeated) {
		t.Fatal("DISTINCT emission changed on repetition")
	}
	queries := 0
	for _, artifact := range emitted.Output.Artifacts {
		if artifact.Query == nil {
			continue
		}
		queries++
		if !artifact.Query.Distinct || !strings.Contains(string(artifact.Bytes), "SELECT DISTINCT ") {
			t.Fatalf("DISTINCT intent missing: %#v, %s", artifact.Query, artifact.Bytes)
		}
	}
	if queries != 8 {
		t.Fatalf("query artifacts = %d, want 8", queries)
	}
	writeAggregateArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")
}

func TestGeneratedDistinctRejectsInvalidSource(t *testing.T) {
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{"unprojected ordering", `Ordering: []declaration.Ordering{{Column: "id", Direction: "asc"}}`, `Ordering: []declaration.Ordering{{Column: "space", Direction: "asc"}}`, analyzer.CodeInvalidRootShape},
		{"wrong bool", `Distinct: true`, `Distinct: "true"`, analyzer.CodeTypeCheck},
		{"wrong request", `PageSize int64`, `PageSize string`, analyzer.CodeAccessContractMismatch},
		{"wrong result", `Title *string`, `Title string`, analyzer.CodeAccessContractMismatch},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, analysis, response := analyzeImportedQueryFixture(t, "distinct-pages", "example.com/distinctfixture", test.from, test.to)
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatalf("invalid DISTINCT accepted: %#v", response.Diagnostics)
			}
			found := false
			for _, diagnostic := range response.Diagnostics {
				found = found || diagnostic.Code == test.code
			}
			if !found {
				t.Fatalf("missing %s diagnostic: %#v", test.code, response.Diagnostics)
			}
			assignments, resources := distinctAssignments()
			request, err := project.PrepareEmitRequest("example.com/distinctfixture", analysis, response, assignments, resources)
			var rejected *project.EmitAnalysisError
			if !errors.As(err, &rejected) || request.Schema != "" {
				t.Fatalf("invalid source reached emission: %s, %v", request.Schema, err)
			}
		})
	}
}

func distinctAssignments() ([]project.Assignment, project.ConfiguredResources) {
	return []project.Assignment{
			{MemberID: "pages.member/v1", Resource: "database.primary", Access: "access.pages"},
			{MemberID: "catalog.member/v1", Resource: "database.primary"},
		}, project.ConfiguredResources{ModulePath: "example.com/distinctfixture", Instances: []project.ConfiguredResource{
			{Name: "access.pages", Provider: "example.com/distinctfixture/dataaccess.New", SourcePath: "plystra.yaml", SourceLine: 3, SourceColumn: 7},
			{Name: "database.primary", Provider: "github.com/plystra/data/postgres.New", SourcePath: "plystra.yaml", SourceLine: 5, SourceColumn: 7, ProviderVisible: true, ResourceID: "data.database/v1"},
		}}
}

func distinctEmitRequest(t *testing.T, analysis protocol.AnalyzeRequest, response protocol.AnalyzeResponse) protocol.EmitRequest {
	t.Helper()
	assignments, resources := distinctAssignments()
	request, err := project.PrepareEmitRequest("example.com/distinctfixture", analysis, response, assignments, resources)
	if err != nil {
		t.Fatal(err)
	}
	return request
}
