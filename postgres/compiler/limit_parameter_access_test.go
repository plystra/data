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

func TestGeneratedParameterLimitBuildsFromSource(t *testing.T) {
	directory, analysis, response := analyzeParameterLimit(t, "", "")
	request := parameterLimitEmitRequest(t, analysis, response)
	emitted := emitAggregateAccess(t, request)
	if repeated := emitAggregateAccess(t, request); !reflect.DeepEqual(emitted, repeated) {
		t.Fatal("parameter limit emission changed on repetition")
	}
	found := 0
	for _, artifact := range emitted.Output.Artifacts {
		if artifact.Query == nil || artifact.Query.LimitParameter == "" {
			continue
		}
		found++
		query := artifact.Query
		if query.LimitParameter != "page-size" {
			t.Fatalf("lost limit parameter metadata: %#v", query)
		}
		placeholder := " LIMIT $1;"
		if query.ID == "list" {
			placeholder = " LIMIT $2;"
			if len(query.Parameters) != 2 || query.Parameters[0].ID != "after" || query.Parameters[1].ID != "page-size" {
				t.Fatalf("lost positional parameter order: %#v", query.Parameters)
			}
		}
		if !strings.Contains(string(artifact.Bytes), placeholder) {
			t.Fatalf("limit is not parameterized: %s", artifact.Bytes)
		}
	}
	if found != 2 {
		t.Fatalf("parameterized query artifacts = %d, want 2", found)
	}
	writeAggregateArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")
}

func TestGeneratedParameterLimitRejectsInvalidSource(t *testing.T) {
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{"missing parameter", `LimitParameter: "page-size"`, `LimitParameter: "missing"`, analyzer.CodeInvalidRootShape},
		{"mixed literal", `LimitParameter: "page-size"`, `HasLimit: true, LimitParameter: "page-size"`, analyzer.CodeInvalidRootShape},
		{"missing grouped ordering", `Ordering: []declaration.Ordering{{Column: "category", Direction: "asc"}}`, `Ordering: []declaration.Ordering{}`, analyzer.CodeInvalidRootShape},
		{"negative plan literal", `Int64: 2`, `Int64: -1`, analyzer.CodeInvalidRootShape},
		{"wrong request field", `PageSize int64`, `PageSize uint64`, analyzer.CodeAccessContractMismatch},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, analysis, response := analyzeParameterLimit(t, test.from, test.to)
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatalf("invalid limit source: status=%s, valid=%v", response.Status, response.Output.Valid)
			}
			matched := false
			for _, diagnostic := range response.Diagnostics {
				matched = matched || diagnostic.Code == test.code
			}
			if !matched {
				t.Fatalf("missing %s diagnostic: %#v", test.code, response.Diagnostics)
			}
			assignments, resources := parameterLimitAssignments()
			request, err := project.PrepareEmitRequest("example.com/limitfixture", analysis, response, assignments, resources)
			var rejected *project.EmitAnalysisError
			if !errors.As(err, &rejected) || request.Schema != "" {
				t.Fatalf("invalid source reached emission: schema=%s, %v", request.Schema, err)
			}
		})
	}
}

func analyzeParameterLimit(t *testing.T, from, to string) (string, protocol.AnalyzeRequest, protocol.AnalyzeResponse) {
	t.Helper()
	directory := t.TempDir()
	repository, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	writeAggregateFile(t, directory, "go.mod", []byte(fmt.Sprintf("module example.com/limitfixture\n\ngo 1.26\n\nrequire github.com/plystra/data v0.0.0\n\nreplace github.com/plystra/data => %q\n", filepath.ToSlash(repository))))
	writeAggregateFile(t, directory, "plystra.yaml", []byte("project: limitfixture\n"))
	changed := false
	for _, file := range []struct{ source, target string }{{"contract.go.txt", "contract/contract.go"}, {"members.go.txt", "model/members.go"}} {
		source, err := os.ReadFile(filepath.Join("testdata", "limit-parameter", file.source))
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
		t.Fatal("limit rejection did not change source")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	staged, err := project.StageAnalyzeInput(ctx, directory, filepath.Join(t.TempDir(), "snapshot"), project.SourceOptions{Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	request := protocol.AnalyzeRequest{
		Schema: protocol.AnalyzeSchema, Phase: protocol.AnalyzePhase, RequestID: "parameter-limit",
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
		t.Fatalf("limit source rejected: %#v", response.Diagnostics)
	}
	return directory, request, response
}

func parameterLimitAssignments() ([]project.Assignment, project.ConfiguredResources) {
	return []project.Assignment{
			{MemberID: "pages.member/v1", Resource: "database.primary", Access: "access.pages"},
			{MemberID: "catalog.member/v1", Resource: "database.primary"},
		}, project.ConfiguredResources{ModulePath: "example.com/limitfixture", Instances: []project.ConfiguredResource{
			{Name: "access.pages", Provider: "example.com/limitfixture/dataaccess.New", SourcePath: "plystra.yaml", SourceLine: 3, SourceColumn: 7},
			{Name: "database.primary", Provider: "github.com/plystra/data/postgres.New", SourcePath: "plystra.yaml", SourceLine: 5, SourceColumn: 7, ProviderVisible: true, ResourceID: "data.database/v1"},
		}}
}

func parameterLimitEmitRequest(t *testing.T, analysis protocol.AnalyzeRequest, response protocol.AnalyzeResponse) protocol.EmitRequest {
	t.Helper()
	assignments, resources := parameterLimitAssignments()
	request, err := project.PrepareEmitRequest("example.com/limitfixture", analysis, response, assignments, resources)
	if err != nil {
		t.Fatal(err)
	}
	return request
}
