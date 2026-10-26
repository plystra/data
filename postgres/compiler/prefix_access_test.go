package compiler_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/project"
	"github.com/plystra/data/protocol"
)

func TestGeneratedTextPrefixBuildsFromSource(t *testing.T) {
	directory, analysis, response := analyzeTextPrefix(t, "", "")
	emitted := emitAggregateAccess(t, textPrefixEmitRequest(t, analysis, response))
	if repeated := emitAggregateAccess(t, textPrefixEmitRequest(t, analysis, response)); !reflect.DeepEqual(emitted, repeated) {
		t.Fatal("prefix emission changed on repetition")
	}
	queries := 0
	for _, artifact := range emitted.Output.Artifacts {
		if artifact.Query == nil {
			continue
		}
		queries++
		if !strings.Contains(string(artifact.Bytes), "pg_catalog.starts_with(") {
			t.Fatalf("prefix SQL missing: %s", artifact.Bytes)
		}
	}
	if queries != 6 {
		t.Fatalf("query artifacts = %d, want 6", queries)
	}
	writeAggregateArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")
}

func TestGeneratedTextPrefixRejectsInvalidSource(t *testing.T) {
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{"wrong column", `Column: "path"}, Value:`, `Column: "id"}, Value:`, analyzer.CodeTypeCheck},
		{"wrong joined column", `Column: "label"}, Value:`, `Column: "node-id"}, Value:`, analyzer.CodeTypeCheck},
		{"right operand", `Kind: declaration.PredicateStartsWith, Left:`, `Kind: declaration.PredicateStartsWith, Right: declaration.ColumnRef{Column: "path"}, Left:`, analyzer.CodeInvalidRootShape},
		{"missing value", `Kind: "string", Set: true, Parameter: "prefix"`, `Kind: "string", Parameter: "prefix"`, analyzer.CodeInvalidRootShape},
		{"wrong Go request", `Prefix string`, `Prefix int64`, analyzer.CodeAccessContractMismatch},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, analysis, response := analyzeTextPrefix(t, test.from, test.to)
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatalf("invalid prefix accepted: %#v", response.Diagnostics)
			}
			found := false
			for _, diagnostic := range response.Diagnostics {
				found = found || diagnostic.Code == test.code
			}
			if !found {
				t.Fatalf("missing %s diagnostic: %#v", test.code, response.Diagnostics)
			}
			assignments, resources := textPrefixAssignments()
			request, err := project.PrepareEmitRequest("example.com/prefixfixture", analysis, response, assignments, resources)
			var rejected *project.EmitAnalysisError
			if !errors.As(err, &rejected) || request.Schema != "" {
				t.Fatalf("invalid source reached emission: %s, %v", request.Schema, err)
			}
		})
	}
}

func analyzeTextPrefix(t *testing.T, from, to string) (string, protocol.AnalyzeRequest, protocol.AnalyzeResponse) {
	t.Helper()
	return analyzeImportedQueryFixture(t, "text-prefix", "example.com/prefixfixture", from, to)
}

func analyzeImportedQueryFixture(t *testing.T, fixture, modulePath, from, to string) (string, protocol.AnalyzeRequest, protocol.AnalyzeResponse) {
	t.Helper()
	return analyzeQuerySourceFixture(t, filepath.Join("testdata", fixture), fixture, modulePath, from, to)
}

func analyzeQuerySourceFixture(t *testing.T, fixtureDirectory, requestID, modulePath, from, to string) (string, protocol.AnalyzeRequest, protocol.AnalyzeResponse) {
	t.Helper()
	directory := t.TempDir()
	repository, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	writeAggregateFile(t, directory, "go.mod", []byte(fmt.Sprintf("module %s\n\ngo 1.26\n\nrequire github.com/plystra/data v0.0.0\n\nreplace github.com/plystra/data => %q\n", modulePath, filepath.ToSlash(repository))))
	writeAggregateFile(t, directory, "plystra.yaml", []byte("project: "+filepath.Base(modulePath)+"\n"))
	changed := false
	for _, file := range []struct{ source, target string }{{"contract.go.txt", "contract/contract.go"}, {"members.go.txt", "model/members.go"}} {
		source, err := os.ReadFile(filepath.Join(fixtureDirectory, file.source))
		if err != nil {
			t.Fatal(err)
		}
		if from != "" && strings.Contains(string(source), from) {
			source = []byte(strings.ReplaceAll(string(source), from, to))
			changed = true
		}
		writeAggregateFile(t, directory, file.target, source)
	}
	if from != "" && !changed {
		t.Fatal("query fixture rejection did not change source")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	staged, err := project.StageAnalyzeInput(ctx, directory, filepath.Join(t.TempDir(), "snapshot"), project.SourceOptions{Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	request := protocol.AnalyzeRequest{
		Schema: protocol.AnalyzeSchema, Phase: protocol.AnalyzePhase, RequestID: requestID,
		Compiler: protocol.CompilerIdentity{
			ModulePath: protocol.ModulePath, ModuleVersion: "v0.0.0-test", ModuleChecksum: "h1:" + base64.StdEncoding.EncodeToString(make([]byte, 32)),
			ManifestDigest: "sha256:" + strings.Repeat("2", 64), CommandImportPath: protocol.CommandImportPath,
			AnalyzeProtocol: protocol.AnalyzeSchema, EmitProtocol: protocol.EmitSchema, DeclarationLanguage: protocol.DeclarationLanguage, GoToolchain: runtime.Version(),
		}, Build: staged.Build, Limits: staged.Manifest.Limits, Snapshot: staged.Manifest,
	}
	request.InputDigest, err = protocol.AnalyzeInputDigest(request.Snapshot, request.Build)
	if err != nil {
		t.Fatal(err)
	}
	var response protocol.AnalyzeResponse
	aggregateFrame(t, request, &response)
	if err := protocol.ValidateAnalyzeResponse(request, response); err != nil {
		t.Fatal(err)
	}
	if from == "" && (response.Status != protocol.StatusSucceeded || len(response.Output.Roots) != 2) {
		t.Fatalf("query fixture source rejected: %#v", response.Diagnostics)
	}
	return directory, request, response
}

func textPrefixAssignments() ([]project.Assignment, project.ConfiguredResources) {
	return []project.Assignment{
			{MemberID: "tree.member/v1", Resource: "database.primary", Access: "access.tree"},
			{MemberID: "catalog.member/v1", Resource: "database.primary"},
		}, project.ConfiguredResources{ModulePath: "example.com/prefixfixture", Instances: []project.ConfiguredResource{
			{Name: "access.tree", Provider: "example.com/prefixfixture/dataaccess.New", SourcePath: "plystra.yaml", SourceLine: 3, SourceColumn: 7},
			{Name: "database.primary", Provider: "github.com/plystra/data/postgres.New", SourcePath: "plystra.yaml", SourceLine: 5, SourceColumn: 7, ProviderVisible: true, ResourceID: "data.database/v1"},
		}}
}

func textPrefixEmitRequest(t *testing.T, analysis protocol.AnalyzeRequest, response protocol.AnalyzeResponse) protocol.EmitRequest {
	t.Helper()
	assignments, resources := textPrefixAssignments()
	request, err := project.PrepareEmitRequest("example.com/prefixfixture", analysis, response, assignments, resources)
	if err != nil {
		t.Fatal(err)
	}
	return request
}
