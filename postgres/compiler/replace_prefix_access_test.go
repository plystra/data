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

func TestGeneratedPrefixReplacementBuildsFromSource(t *testing.T) {
	directory, analysis, response := analyzeImportedQueryFixture(t, "replace-prefix", "example.com/rewritefixture", "", "")
	request := prefixReplacementEmitRequest(t, analysis, response)
	emitted := emitAggregateAccess(t, request)
	if repeated := emitAggregateAccess(t, request); !reflect.DeepEqual(emitted, repeated) {
		t.Fatal("replacement emission changed on repetition")
	}
	replacements := 0
	for _, artifact := range emitted.Output.Artifacts {
		if artifact.Query != nil && artifact.Query.Operation == "update" {
			replacements++
			if !strings.Contains(string(artifact.Bytes), "CASE WHEN pg_catalog.starts_with(") || !strings.Contains(string(artifact.Bytes), "pg_catalog.substr(") {
				t.Fatalf("replacement SQL missing: %s", artifact.Bytes)
			}
		}
	}
	if replacements != 3 {
		t.Fatalf("replacement query artifacts = %d, want 3", replacements)
	}
	writeAggregateArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")
}

func TestGeneratedPrefixReplacementRejectsInvalidSource(t *testing.T) {
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{"non-text target", `{Column: "path", ReplacePrefix:`, `{Column: "id", ReplacePrefix:`, analyzer.CodeTypeCheck},
		{"missing replacement", `With: declaration.Value{Kind: "string", Set: true, Parameter: "with"}`, `With: declaration.Value{Kind: "string", Parameter: "with"}`, analyzer.CodeInvalidRootShape},
		{"mixed increment", `ReplacePrefix: declaration.PrefixReplacement{`, `Increment: true, ReplacePrefix: declaration.PrefixReplacement{`, analyzer.CodeInvalidRootShape},
		{"wrong request", `type Key struct{ ID int64 }`, `type Key struct{ ID string }`, analyzer.CodeAccessContractMismatch},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, analysis, response := analyzeImportedQueryFixture(t, "replace-prefix", "example.com/rewritefixture", test.from, test.to)
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatalf("invalid replacement accepted: %#v", response.Diagnostics)
			}
			found := false
			for _, diagnostic := range response.Diagnostics {
				found = found || diagnostic.Code == test.code
			}
			if !found {
				t.Fatalf("missing %s diagnostic: %#v", test.code, response.Diagnostics)
			}
			assignments, resources := prefixReplacementAssignments()
			request, err := project.PrepareEmitRequest("example.com/rewritefixture", analysis, response, assignments, resources)
			var rejected *project.EmitAnalysisError
			if !errors.As(err, &rejected) || request.Schema != "" {
				t.Fatalf("invalid replacement reached emission: %s, %v", request.Schema, err)
			}
		})
	}
}

func prefixReplacementAssignments() ([]project.Assignment, project.ConfiguredResources) {
	return []project.Assignment{
			{MemberID: "rewrite.member/v1", Resource: "database.primary", Access: "access.rewrite"},
			{MemberID: "catalog.member/v1", Resource: "database.primary"},
		}, project.ConfiguredResources{ModulePath: "example.com/rewritefixture", Instances: []project.ConfiguredResource{
			{Name: "access.rewrite", Provider: "example.com/rewritefixture/dataaccess.New", SourcePath: "plystra.yaml", SourceLine: 3, SourceColumn: 7},
			{Name: "database.primary", Provider: "github.com/plystra/data/postgres.New", SourcePath: "plystra.yaml", SourceLine: 5, SourceColumn: 7, ProviderVisible: true, ResourceID: "data.database/v1"},
		}}
}

func prefixReplacementEmitRequest(t *testing.T, analysis protocol.AnalyzeRequest, response protocol.AnalyzeResponse) protocol.EmitRequest {
	t.Helper()
	assignments, resources := prefixReplacementAssignments()
	request, err := project.PrepareEmitRequest("example.com/rewritefixture", analysis, response, assignments, resources)
	if err != nil {
		t.Fatal(err)
	}
	return request
}
