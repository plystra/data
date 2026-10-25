package protocol_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/protocol"
)

func TestEmitIntegrationMemberGeneratedProvider(t *testing.T) {
	directory := writeIntegrationMemberFixture(t)
	for _, race := range []bool{false, true} {
		args := []string{"test", "-mod=mod"}
		if race {
			args = append(args, "-race")
		}
		args = append(args, "./checks", "-run", "^TestGeneratedIntegrationProviderContract$", "-count=1", "-timeout=60s")
		runIntegrationGo(t, directory, args...)
	}
}

func TestIntegrationMemberRejectsUnimportedInvisibleOrCrossResource(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*analyzer.Snapshot)
		code analyzer.DiagnosticCode
	}{
		{"missing explicit import", func(snapshot *analyzer.Snapshot) {
			file := &snapshot.Packages[4].Files[0]
			file.Content = bytes.Replace(file.Content, []byte(`[]string{"accounts.store/v1", "members.store/v1"}`), []byte(`[]string{"accounts.store/v1"}`), 1)
		}, analyzer.CodeUnresolvedReference},
		{"invisible upstream root", func(snapshot *analyzer.Snapshot) {
			snapshot.Packages[3].RootEligibility = analyzer.RootSupport
		}, analyzer.CodeUnresolvedReference},
	} {
		t.Run(test.name, func(t *testing.T) {
			snapshot := integrationMemberSnapshot(t)
			test.edit(&snapshot)
			request := integrationAnalyzeRequest(t, snapshot)
			var response protocol.AnalyzeResponse
			invokeIntegrationCompiler(t, "", request, &response)
			if err := protocol.ValidateAnalyzeResponse(request, response); err != nil {
				t.Fatal(err)
			}
			if response.Status != protocol.StatusRejected || response.Output.Valid || !hasDiagnosticCode(response.Diagnostics, test.code) {
				t.Fatalf("unauthorized reference: status=%s valid=%v diagnostics=%#v", response.Status, response.Output.Valid, response.Diagnostics)
			}
		})
	}
	for _, member := range []string{"accounts.store/v1", "members.store/v1"} {
		for _, inactive := range []bool{false, true} {
			t.Run(member+"/inactive="+strconv.FormatBool(inactive), func(t *testing.T) {
				request := integrationEmitRequest(t, "", integrationMemberSnapshot(t))
				for i, assignment := range request.Assignments {
					if assignment.MemberID != member {
						continue
					}
					if inactive {
						request.Assignments = slices.Delete(request.Assignments, i, i+1)
					} else {
						request.Assignments[i].Resource = "database.secondary"
						request.Assignments[i].AllowedRoot = "dataaccess/database.secondary"
					}
					break
				}
				assertIntegrationEmitRejected(t, request)
			})
		}
	}
	t.Run("restricted access visibility", func(t *testing.T) {
		snapshot := integrationMemberSnapshot(t)
		const restricted = "example.com/integrationfixture/internal/contract"
		snapshot.Packages[1].ImportPath = restricted
		snapshot.Packages[4].Files[0].Content = bytes.ReplaceAll(snapshot.Packages[4].Files[0].Content, []byte("example.com/integrationfixture/contract"), []byte(restricted))
		snapshot.Resources[0].ImportPath = restricted
		assertIntegrationEmitRejected(t, integrationEmitRequest(t, "", snapshot))
	})
}

func assertIntegrationEmitRejected(t *testing.T, request protocol.EmitRequest) {
	t.Helper()
	refreshEmitDigest(t, &request)
	var response protocol.EmitResponse
	invokeIntegrationCompiler(t, "", request, &response)
	if err := protocol.ValidateEmitResponse(request, response); err != nil {
		t.Fatal(err)
	}
	if response.Status != protocol.StatusRejected || len(response.Output.Artifacts) != 0 || !hasDiagnosticCode(response.Diagnostics, analyzer.CodeEmitBackend) {
		t.Fatalf("invalid integration emitted partial artifacts: %#v", response)
	}
}

func integrationMemberSnapshot(t *testing.T) analyzer.Snapshot {
	t.Helper()
	declarations := analyzer.Package{ImportPath: "github.com/plystra/data/declaration", RootEligibility: analyzer.RootSupport}
	files, err := os.ReadDir(filepath.Join("..", "declaration"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".go") || strings.HasSuffix(file.Name(), "_test.go") {
			continue
		}
		content, err := os.ReadFile(filepath.Join("..", "declaration", file.Name()))
		if err != nil {
			t.Fatal(err)
		}
		declarations.Files = append(declarations.Files, analyzer.SourceFile{Path: "declaration/" + file.Name(), Content: content})
	}
	snapshot := analyzer.Snapshot{Packages: []analyzer.Package{declarations}}
	for _, fixture := range []struct{ file, directory, pkg string }{
		{"contract.go.txt", "contract", "contract"},
		{"accounts.go.txt", "accounts", "accounts"},
		{"members.go.txt", "members", "members"},
		{"member.go.txt", "integration", "integration"},
	} {
		eligibility := analyzer.RootEligible
		if fixture.pkg == "contract" {
			eligibility = analyzer.RootSupport
		}
		snapshot.Packages = append(snapshot.Packages, analyzer.Package{
			ImportPath: "example.com/integrationfixture/" + fixture.pkg, RootEligibility: eligibility,
			Files: []analyzer.SourceFile{{Path: fixture.directory + "/member.go", Content: integrationFixtureFile(t, fixture.file)}},
		})
	}
	// Type-check the real declaration package and context exports, without stubs
	// or executing the authored packages. This command neither loads nor runs tests.
	output := runIntegrationGo(t, "..", "list", "-deps", "-export", "-f", "{{if .Standard}}{{.ImportPath}}|{{.Export}}{{end}}", "context", "github.com/plystra/data/declaration")
	for _, line := range strings.Split(string(output), "\n") {
		importPath, file, ok := strings.Cut(strings.TrimSpace(line), "|")
		if !ok || file == "" {
			continue
		}
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		snapshot.StandardExports = append(snapshot.StandardExports, analyzer.StandardExport{ImportPath: importPath, Content: content})
	}
	snapshot.Resources = []analyzer.ResourceContract{{ImportPath: "example.com/integrationfixture/contract", TypeName: "Resource", ID: "enrollment.access/v1"}}
	return snapshot
}

func integrationAnalyzeRequest(t *testing.T, snapshot analyzer.Snapshot) protocol.AnalyzeRequest {
	t.Helper()
	request := validRequest(t)
	request.Build = protocol.BuildContext{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH}
	request.Compiler.GoToolchain = runtime.Version()
	replaceRequestSnapshot(t, &request, snapshot)
	return request
}

func integrationEmitRequest(t *testing.T, binary string, snapshot analyzer.Snapshot) protocol.EmitRequest {
	t.Helper()
	analysis := integrationAnalyzeRequest(t, snapshot)
	var analyzed protocol.AnalyzeResponse
	invokeIntegrationCompiler(t, binary, analysis, &analyzed)
	if err := protocol.ValidateAnalyzeResponse(analysis, analyzed); err != nil {
		t.Fatal(err)
	}
	if analyzed.Status != protocol.StatusSucceeded || len(analyzed.Output.Roots) != 3 {
		t.Fatalf("integration analysis: %#v", analyzed.Diagnostics)
	}
	request := protocol.EmitRequest{
		Schema: protocol.EmitSchema, Phase: protocol.EmitPhase, RequestID: "integration-emit",
		Compiler: analysis.Compiler, Build: analysis.Build, Limits: analysis.Limits,
		Analyze: analyzed.Output, AnalyzeDigest: analyzed.OutputDigest,
		FrozenModelDigest: "sha256:" + strings.Repeat("4", 64),
	}
	for _, root := range analyzed.Output.Roots {
		request.Assignments = append(request.Assignments, protocol.EmitAssignment{
			MemberID: root.MemberID, Resource: "database.primary", ResourceContract: "data.database/v1",
			Provider: "github.com/plystra/data/postgres.New", Backend: "postgres/v1", AllowedRoot: "dataaccess/database.primary",
		})
		if root.MemberID != "enrollment.writer/v1" && (!root.MigrationOnly || len(root.Model.Imports) != 0 || len(root.Model.Queries) != 0 || len(root.Model.Plans) != 0) {
			t.Fatal("integration changed upstream ownership")
		}
	}
	refreshEmitDigest(t, &request)
	return request
}

func invokeIntegrationCompiler(t *testing.T, binary string, request, response any) {
	t.Helper()
	var input, output bytes.Buffer
	if err := protocol.WriteFrame(&input, request); err != nil {
		t.Fatal(err)
	}
	if binary == "" {
		if err := protocol.Run(&input, &output); err != nil {
			t.Fatal(err)
		}
	} else {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, binary)
		command.Stdin, command.Stdout = &input, &output
		var stderr bytes.Buffer
		command.Stderr = &stderr
		if err := command.Run(); err != nil || stderr.Len() != 0 {
			t.Fatalf("public compiler: %v, %s", err, &stderr)
		}
	}
	if err := protocol.ReadFrame(&output, response); err != nil || output.Len() != 0 {
		t.Fatalf("compiler response frame: %v, trailing bytes=%d", err, output.Len())
	}
}

func writeIntegrationMemberFixture(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	repository, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "plystra-data-compiler")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	runIntegrationGo(t, repository, "build", "-mod=readonly", "-buildvcs=false", "-o", binary, "./cmd/plystra-data-compiler")
	request := integrationEmitRequest(t, binary, integrationMemberSnapshot(t))
	var response protocol.EmitResponse
	invokeIntegrationCompiler(t, binary, request, &response)
	if err := protocol.ValidateEmitResponse(request, response); err != nil {
		t.Fatal(err)
	}
	if response.Status != protocol.StatusSucceeded {
		t.Fatalf("integration emit: %#v", response.Diagnostics)
	}
	write := func(name string, content []byte) {
		t.Helper()
		file := filepath.Join(directory, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, content, 0644); err != nil {
			t.Fatal(err)
		}
	}
	providers, plans, joins := 0, 0, 0
	for _, artifact := range response.Output.Artifacts {
		write(artifact.Path, artifact.Bytes)
		if strings.HasSuffix(artifact.Path, "/provider.go") {
			providers++
		}
		if artifact.Plan != nil {
			plans++
			if len(artifact.Plan.Statements) != 2 || !reflect.DeepEqual(artifact.OwningMembers, []string{"enrollment.writer/v1"}) {
				t.Fatal("integration plan lost local query ownership or statement order")
			}
		}
		if artifact.Query != nil && artifact.Query.ID == "read-enrollment" {
			joins++
			if !bytes.Contains(artifact.Bytes, []byte(`"accounts"."accounts"`)) || !bytes.Contains(artifact.Bytes, []byte(`"members"."members"`)) {
				t.Fatal("integration query lost its imported tables")
			}
		}
		if strings.HasSuffix(artifact.Path, "/schema/schema.sql") {
			if !reflect.DeepEqual(artifact.OwningMembers, []string{"accounts.store/v1", "enrollment.writer/v1", "members.store/v1"}) {
				t.Fatal("shared schema lost upstream table ownership")
			}
			write("checks/schema.sql", artifact.Bytes)
		}
	}
	if providers != 1 || plans != 1 || joins != 1 {
		t.Fatalf("integration artifact inventory: providers=%d plans=%d joins=%d", providers, plans, joins)
	}
	write("go.mod", []byte("module example.com/integrationfixture\n\ngo 1.26\n\nrequire github.com/plystra/data v0.0.0\n\nreplace github.com/plystra/data => "+strconv.Quote(filepath.ToSlash(repository))+"\n"))
	write("contract/contract.go", integrationFixtureFile(t, "contract.go.txt"))
	write("checks/provider_test.go", integrationFixtureFile(t, "provider_test.go.txt"))
	write("checks/provider_integration_test.go", integrationFixtureFile(t, "provider_integration_test.go.txt"))
	return directory
}

func integrationFixtureFile(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", "integrationmember", name))
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func runIntegrationGo(t *testing.T, directory string, args ...string) []byte {
	t.Helper()
	if len(args) != 0 && args[0] == "test" && !slices.Contains(args, "-run") {
		t.Fatal("generated fixture tests require an explicit named selection")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "go", args...)
	command.Dir = directory
	command.Env = append(os.Environ(), "GOWORK=off", "GOENV=off", "GOFLAGS=", "GOTOOLCHAIN=local", "GOPROXY=off", "GOSUMDB=off")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("go %v: %v\n%s", args, err, output)
	}
	return output
}
