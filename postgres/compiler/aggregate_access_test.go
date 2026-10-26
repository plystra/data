package compiler_test

import (
	"bytes"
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

func TestGeneratedAggregateAccessBuildsFromSource(t *testing.T) {
	directory, analysis, response := analyzeAggregateAccess(t, "", "")
	request := aggregateEmitRequest(t, analysis, response)
	emitted := emitAggregateAccess(t, request)
	var repeated protocol.EmitResponse
	aggregateFrame(t, request, &repeated)
	if !reflect.DeepEqual(emitted, repeated) {
		t.Fatal("unchanged accepted input changed aggregate artifacts")
	}
	writeAggregateArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")

	assignments, configured := aggregateAssignments()
	assignments[1].Resource = "database.other"
	if rejected, err := project.PrepareEmitRequest("example.com/aggregatefixture", analysis, response, assignments, configured); !errors.Is(err, project.ErrInvalidActivation) || rejected.Schema != "" {
		t.Fatalf("cross-Resource aggregate import accepted: %#v, %v", rejected, err)
	}
	assignments, configured = aggregateAssignments()
	configured.Instances[1].Provider = "example.com/unsupported.New"
	if rejected, err := project.PrepareEmitRequest("example.com/aggregatefixture", analysis, response, assignments, configured); !errors.Is(err, project.ErrDatabaseSelection) || rejected.Schema != "" {
		t.Fatalf("unsupported aggregate backend accepted: %#v, %v", rejected, err)
	}
}

func TestGeneratedAggregateAccessRejectsWrongContracts(t *testing.T) {
	for _, test := range []struct{ name, from, to string }{
		{"nullable joined group", "Region  *string", "Region  string"},
		{"nullable aggregate", "Minimum *int64", "Minimum int64"},
		{"HAVING request scalar", "Threshold float64", "Threshold int64"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, request, response := analyzeAggregateAccess(t, test.from, test.to)
			if response.Status != protocol.StatusRejected {
				t.Fatalf("invalid aggregate contract accepted: %#v", response)
			}
			matched := false
			for _, diagnostic := range response.Diagnostics {
				matched = matched || diagnostic.Code == analyzer.CodeAccessContractMismatch
			}
			if !matched {
				t.Fatalf("missing access-contract diagnostic: %#v", response.Diagnostics)
			}
			assignments, configured := aggregateAssignments()
			emit, err := project.PrepareEmitRequest("example.com/aggregatefixture", request, response, assignments, configured)
			var rejected *project.EmitAnalysisError
			if !errors.As(err, &rejected) || emit.Schema != "" || len(rejected.Diagnostics) == 0 {
				t.Fatalf("rejected aggregate analysis reached emission: %#v, %v", emit, err)
			}
		})
	}
}

func TestGeneratedAggregateAccessRejectsIgnoredHavingOperands(t *testing.T) {
	const from = `Kind: "greater-equal", Left: declaration.ColumnRef{Column: "rows"}, Value: declaration.Value{Kind: "int64", Set: true, Parameter: "minimum"}`
	for _, test := range []struct{ name, to string }{
		{"comparison parameter", `Kind: "greater-equal", Left: declaration.ColumnRef{Column: "rows"}, Right: declaration.ColumnRef{Column: "matched"}, Value: declaration.Value{Kind: "int64", Parameter: "minimum"}`},
		{"null parameter", `Kind: "is-null", Left: declaration.ColumnRef{Column: "rows"}, Value: declaration.Value{Kind: "int64", Parameter: "minimum"}`},
		{"not-null parameter", `Kind: "is-not-null", Left: declaration.ColumnRef{Column: "rows"}, Value: declaration.Value{Kind: "int64", Parameter: "minimum"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, request, response := analyzeAggregateAccess(t, from, test.to)
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatalf("ignored HAVING operand: status=%s, valid=%v", response.Status, response.Output.Valid)
			}
			for _, root := range response.Output.Roots {
				if root.MemberID == "rollups.member/v1" {
					t.Fatal("invalid grouped member retained in analysis")
				}
			}
			matched := false
			for _, diagnostic := range response.Diagnostics {
				matched = matched || diagnostic.Code == analyzer.CodeInvalidRootShape
			}
			if !matched {
				t.Fatalf("missing declaration-shape diagnostic: %#v", response.Diagnostics)
			}
			assignments, configured := aggregateAssignments()
			emit, err := project.PrepareEmitRequest("example.com/aggregatefixture", request, response, assignments, configured)
			var rejected *project.EmitAnalysisError
			if !errors.As(err, &rejected) || emit.Schema != "" || len(rejected.Diagnostics) == 0 {
				t.Fatalf("ignored operand reached emission: %#v, %v", emit, err)
			}
		})
	}
}

// Analyze the real declaration dependency and standard-library type exports;
// no synthetic accepted method identities are supplied to the emitter.
func analyzeAggregateAccess(t *testing.T, from, to string) (string, protocol.AnalyzeRequest, protocol.AnalyzeResponse) {
	t.Helper()
	directory := t.TempDir()
	repository, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	writeAggregateFile(t, directory, "go.mod", []byte(fmt.Sprintf("module example.com/aggregatefixture\n\ngo 1.26\n\nrequire github.com/plystra/data v0.0.0\n\nreplace github.com/plystra/data => %q\n", filepath.ToSlash(repository))))
	writeAggregateFile(t, directory, "plystra.yaml", []byte("project: aggregatefixture\n"))
	changed := false
	for _, file := range []struct{ source, target string }{
		{"contract.go.txt", "contract/contract.go"},
		{"members.go.txt", "model/members.go"},
	} {
		source, err := os.ReadFile(filepath.Join("testdata", "aggregate-access", file.source))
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
		t.Fatal("aggregate rejection did not change its source")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	staged, err := project.StageAnalyzeInput(ctx, directory, filepath.Join(t.TempDir(), "snapshot"), project.SourceOptions{Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	request := protocol.AnalyzeRequest{
		Schema: protocol.AnalyzeSchema, Phase: protocol.AnalyzePhase, RequestID: "aggregate-access",
		Compiler: protocol.CompilerIdentity{
			ModulePath: protocol.ModulePath, ModuleVersion: "v0.0.0-test", ModuleChecksum: "h1:" + base64.StdEncoding.EncodeToString(make([]byte, 32)),
			ManifestDigest: "sha256:" + strings.Repeat("2", 64), CommandImportPath: protocol.CommandImportPath,
			AnalyzeProtocol: protocol.AnalyzeSchema, EmitProtocol: protocol.EmitSchema, DeclarationLanguage: protocol.DeclarationLanguage, GoToolchain: runtime.Version(),
		},
		Build: staged.Build, Limits: staged.Manifest.Limits, Snapshot: staged.Manifest,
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
		t.Fatalf("aggregate source rejected: %#v", response)
	}
	return directory, request, response
}

func aggregateAssignments() ([]project.Assignment, project.ConfiguredResources) {
	return []project.Assignment{
			{MemberID: "rollups.member/v1", Resource: "database.primary", Access: "access.rollups"},
			{MemberID: "metrics.member/v1", Resource: "database.primary"},
		}, project.ConfiguredResources{ModulePath: "example.com/aggregatefixture", Instances: []project.ConfiguredResource{
			{Name: "access.rollups", Provider: "example.com/aggregatefixture/dataaccess.New", SourcePath: "plystra.yaml", SourceLine: 3, SourceColumn: 7},
			{Name: "database.primary", Provider: "github.com/plystra/data/postgres.New", SourcePath: "plystra.yaml", SourceLine: 5, SourceColumn: 7, ProviderVisible: true, ResourceID: "data.database/v1"},
		}}
}

func aggregateEmitRequest(t *testing.T, analysis protocol.AnalyzeRequest, response protocol.AnalyzeResponse) protocol.EmitRequest {
	t.Helper()
	assignments, configured := aggregateAssignments()
	request, err := project.PrepareEmitRequest("example.com/aggregatefixture", analysis, response, assignments, configured)
	if err != nil {
		t.Fatal(err)
	}
	return request
}

func emitAggregateAccess(t *testing.T, request protocol.EmitRequest) protocol.EmitResponse {
	t.Helper()
	var response protocol.EmitResponse
	aggregateFrame(t, request, &response)
	if err := protocol.ValidateEmitResponse(request, response); err != nil || response.Status != protocol.StatusSucceeded {
		t.Fatalf("aggregate emission failed: %#v, %v", response, err)
	}
	return response
}

func aggregateFrame(t *testing.T, request, response any) {
	t.Helper()
	var input, output bytes.Buffer
	if err := protocol.WriteFrame(&input, request); err != nil {
		t.Fatal(err)
	}
	if err := protocol.Run(&input, &output); err != nil {
		t.Fatal(err)
	}
	if err := protocol.ReadFrame(&output, response); err != nil || output.Len() != 0 {
		t.Fatalf("aggregate compiler frame: %v, remaining %d", err, output.Len())
	}
}

func writeAggregateArtifacts(t *testing.T, directory string, response protocol.EmitResponse) {
	t.Helper()
	providers := 0
	for _, artifact := range response.Output.Artifacts {
		if strings.HasSuffix(artifact.Path, "/provider.go") {
			providers++
		}
		writeAggregateFile(t, directory, artifact.Path, artifact.Bytes)
	}
	if providers != 1 {
		t.Fatalf("expected one access provider and none for NoAccess, got %d", providers)
	}
}

func writeAggregateFile(t *testing.T, directory, name string, content []byte) {
	t.Helper()
	path := filepath.Join(directory, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0644); err != nil {
		t.Fatal(err)
	}
}
