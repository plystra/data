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

func TestGeneratedAccessSplitPackageContractsBuildFromSource(t *testing.T) {
	directory, _, emitted := splitAccessFixture(t, "", "")
	writeAggregateArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")
}

func TestGeneratedAccessSplitPackageContractsRejectWrongFields(t *testing.T) {
	for _, test := range []struct{ name, file, replacement string }{
		{"request scalar", "request.go.txt", "string"},
		{"nullable result", "row.go.txt", "string"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, response, _ := splitAccessFixture(t, test.file, test.replacement)
			if response.Status != protocol.StatusRejected {
				t.Fatal("wrong split-package contract accepted by analysis")
			}
			for _, diagnostic := range response.Diagnostics {
				if diagnostic.Code == analyzer.CodeAccessContractMismatch {
					return
				}
			}
			t.Fatal("missing access-contract diagnostic")
		})
	}
}

func splitAccessFixture(t *testing.T, invalidFile, replacement string) (string, protocol.AnalyzeResponse, protocol.EmitResponse) {
	t.Helper()
	directory := t.TempDir()
	repository, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	writeAggregateFile(t, directory, "go.mod", []byte(fmt.Sprintf("module example.com/splitfixture\n\ngo 1.26\n\nrequire github.com/plystra/data v0.0.0\n\nreplace github.com/plystra/data => %q\n", filepath.ToSlash(repository))))
	writeAggregateFile(t, directory, "plystra.yaml", []byte("project: splitfixture\n"))
	for _, file := range []struct{ source, target string }{
		{"contract.go.txt", "contract/contract.go"},
		{"request.go.txt", "requests/request.go"},
		{"row.go.txt", "rows/row.go"},
		{"member.go.txt", "model/member.go"},
	} {
		source, err := os.ReadFile(filepath.Join("testdata", "split-access", file.source))
		if err != nil {
			t.Fatal(err)
		}
		if file.source == invalidFile {
			from := "int64"
			if invalidFile == "row.go.txt" {
				from = "*string"
			}
			if !strings.Contains(string(source), from) {
				t.Fatal("contract rejection did not change source")
			}
			source = []byte(strings.ReplaceAll(string(source), from, replacement))
		}
		writeAggregateFile(t, directory, file.target, source)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	staged, err := project.StageAnalyzeInput(ctx, directory, filepath.Join(t.TempDir(), "snapshot"), project.SourceOptions{Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	request := protocol.AnalyzeRequest{Schema: protocol.AnalyzeSchema, Phase: protocol.AnalyzePhase, RequestID: "split-access",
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
	if invalidFile == "" {
		if response.Status != protocol.StatusSucceeded || len(response.Output.Roots) != 1 || len(response.Output.Roots[0].QueryMethods) != 3 {
			t.Fatalf("split-package source rejected: %#v", response)
		}
		for _, method := range response.Output.Roots[0].QueryMethods {
			if method.RequestPackage != "example.com/splitfixture/requests" || method.RequestType != "Request" || method.RowPackage != "example.com/splitfixture/rows" || method.RowType != "Row" {
				t.Fatalf("split-package identity lost: %#v", method)
			}
		}
	}
	emit, err := project.PrepareEmitRequest("example.com/splitfixture", request, response,
		[]project.Assignment{{MemberID: "records.member/v1", Resource: "database.primary", Access: "access.records"}},
		project.ConfiguredResources{ModulePath: "example.com/splitfixture", Instances: []project.ConfiguredResource{
			{Name: "access.records", Provider: "example.com/splitfixture/dataaccess.New", SourcePath: "plystra.yaml", SourceLine: 3, SourceColumn: 7},
			{Name: "database.primary", Provider: "github.com/plystra/data/postgres.New", SourcePath: "plystra.yaml", SourceLine: 5, SourceColumn: 7, ProviderVisible: true, ResourceID: "data.database/v1"},
		}})
	if invalidFile != "" {
		var rejected *project.EmitAnalysisError
		if !errors.As(err, &rejected) || emit.Schema != "" || len(rejected.Diagnostics) == 0 {
			t.Fatalf("rejected split-package analysis reached emission: %#v, %v", emit, err)
		}
		return directory, response, protocol.EmitResponse{}
	}
	if err != nil {
		t.Fatal(err)
	}
	emitted := emitAggregateAccess(t, emit)
	var repeated protocol.EmitResponse
	aggregateFrame(t, emit, &repeated)
	if !reflect.DeepEqual(emitted, repeated) {
		t.Fatal("unchanged split-package input changed artifacts")
	}
	return directory, response, emitted
}
