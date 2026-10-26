package compiler_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/project"
	"github.com/plystra/data/protocol"
)

func TestGeneratedTextSuffixBuildsFromSource(t *testing.T) {
	directory, analysis, response := analyzeTextSuffix(t, "", "")
	request := textSuffixEmitRequest(t, analysis, response)
	emitted := emitAggregateAccess(t, request)
	if repeated := emitAggregateAccess(t, request); !reflect.DeepEqual(emitted, repeated) {
		t.Fatal("suffix emission changed on repetition")
	}
	queries := 0
	for _, artifact := range emitted.Output.Artifacts {
		if artifact.Query == nil {
			continue
		}
		queries++
		if !strings.Contains(string(artifact.Bytes), "pg_catalog.right(") || !strings.Contains(string(artifact.Bytes), "pg_catalog.length(") {
			t.Fatalf("suffix SQL missing: %s", artifact.Bytes)
		}
	}
	if queries != 6 {
		t.Fatalf("query artifacts = %d, want 6", queries)
	}
	writeAggregateArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")
}

func TestGeneratedTextSuffixRejectsInvalidSource(t *testing.T) {
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{"wrong column", `Column: "path"}, Value:`, `Column: "id"}, Value:`, analyzer.CodeTypeCheck},
		{"wrong joined column", `Column: "label"}, Value:`, `Column: "node-id"}, Value:`, analyzer.CodeTypeCheck},
		{"right operand", `Kind: declaration.PredicateEndsWith, Left:`, `Kind: declaration.PredicateEndsWith, Right: declaration.ColumnRef{Column: "path"}, Left:`, analyzer.CodeInvalidRootShape},
		{"missing value", `Kind: "string", Set: true, Parameter: "needle"`, `Kind: "string", Parameter: "needle"`, analyzer.CodeInvalidRootShape},
		{"wrong Go request", `Needle string`, `Needle int64`, analyzer.CodeAccessContractMismatch},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, analysis, response := analyzeTextSuffix(t, test.from, test.to)
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatalf("invalid suffix accepted: %#v", response.Diagnostics)
			}
			found := false
			for _, diagnostic := range response.Diagnostics {
				found = found || diagnostic.Code == test.code
			}
			if !found {
				t.Fatalf("missing %s diagnostic: %#v", test.code, response.Diagnostics)
			}
			assignments, resources := textSuffixAssignments()
			request, err := project.PrepareEmitRequest("example.com/suffixfixture", analysis, response, assignments, resources)
			var rejected *project.EmitAnalysisError
			if !errors.As(err, &rejected) || request.Schema != "" {
				t.Fatalf("invalid source reached emission: %s, %v", request.Schema, err)
			}
		})
	}
}

func analyzeTextSuffix(t *testing.T, from, to string) (string, protocol.AnalyzeRequest, protocol.AnalyzeResponse) {
	t.Helper()
	fixture := t.TempDir()
	for _, name := range []string{"contract.go.txt", "members.go.txt"} {
		source, err := os.ReadFile(filepath.Join("testdata", "text-contains", name))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.NewReplacer(
			"containsfixture", "suffixfixture",
			"PredicateContains", "PredicateEndsWith",
			"Contains(context.Context", "Suffix(context.Context",
			`Method: "Contains"`, `Method: "Suffix"`,
			`"contains"`, `"ends-with"`,
			`String: "100%_\\'"`, `String: "100%_\\'child"`,
		).Replace(string(source))
		writeAggregateFile(t, fixture, name, []byte(text))
	}
	return analyzeQuerySourceFixture(t, fixture, "text-suffix", "example.com/suffixfixture", from, to)
}

func textSuffixAssignments() ([]project.Assignment, project.ConfiguredResources) {
	assignments, resources := textPrefixAssignments()
	resources.ModulePath = "example.com/suffixfixture"
	resources.Instances[0].Provider = "example.com/suffixfixture/dataaccess.New"
	return assignments, resources
}

func textSuffixEmitRequest(t *testing.T, analysis protocol.AnalyzeRequest, response protocol.AnalyzeResponse) protocol.EmitRequest {
	t.Helper()
	assignments, resources := textSuffixAssignments()
	request, err := project.PrepareEmitRequest("example.com/suffixfixture", analysis, response, assignments, resources)
	if err != nil {
		t.Fatal(err)
	}
	return request
}
