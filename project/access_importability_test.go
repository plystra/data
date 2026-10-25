package project_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/project"
	"github.com/plystra/data/protocol"
)

func TestPrepareEmitRequestRequiresImportableAccessContract(t *testing.T) {
	dataRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	compiler := filepath.Join(t.TempDir(), "plystra-data-compiler")
	if runtime.GOOS == "windows" {
		compiler += ".exe"
	}
	buildContext, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	build := exec.CommandContext(buildContext, "go", "build", "-mod=readonly", "-o", compiler, "./cmd/plystra-data-compiler")
	build.Dir = dataRoot
	build.Env = append(os.Environ(), "GOWORK=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build compiler: %v\n%s", err, output)
	}
	for _, test := range []struct {
		name, packageName string
		noAccess          bool
		external          bool
	}{
		{name: "library", packageName: "model"},
		{name: "command contract", packageName: "main"},
		{name: "command NoAccess", packageName: "main", noAccess: true},
		{name: "command with library access", packageName: "main", external: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			root := t.TempDir()
			writeProjectFile(t, root, "go.mod", fmt.Sprintf("module example.com/app\ngo 1.26\nrequire github.com/plystra/data v0.0.0\nreplace github.com/plystra/data => %q\n", filepath.ToSlash(dataRoot)))
			writeProjectFile(t, root, "plystra.yaml", "project: app\n")
			member := `var Accounts = declaration.Member[Resource]{Namespace:"accounts",Tables:[]declaration.Table{{ID:"users",Columns:[]declaration.Column{{ID:"id",Type:"int64"}}}},Queries:[]declaration.Query{{ID:"read",Method:"Read",Cardinality:"many",Operation:"select",Table:declaration.Ref{Symbol:"users"},Projection:[]declaration.Projection{{Column:"id"}},Results:[]declaration.ResultField{{ID:"id",GoField:"ID",Source:"id",Type:"int64"}}}}}`
			if test.noAccess {
				member = `var Accounts = declaration.Member[declaration.NoAccess]{Namespace:"accounts"}`
			}
			source := "package " + test.packageName + `
import("context";"github.com/plystra/data/declaration")
//plystra:resource accounts.access/v1
type Resource interface{Read(context.Context, Request)([]Row,error)}
type Request struct{}
type Row struct{ID int64}
//plystra:data accounts.user/v1
` + member + `
func main(){}
func init(){panic("authored initialization must not execute")}
`
			if test.external {
				writeProjectFile(t, root, "access/resource.go", `package access
import "context"
//plystra:resource accounts.access/v1
type Resource interface{Read(context.Context, Request)([]Row,error)}
type Request struct{}
type Row struct{ID int64}
`)
				source = `package main
import("example.com/app/access";"github.com/plystra/data/declaration")
//plystra:data accounts.user/v1
` + strings.Replace(member, "Member[Resource]", "Member[access.Resource]", 1) + `
func main(){}
func init(){panic("authored initialization must not execute")}
`
			}
			writeProjectFile(t, root, "model/member.go", source)
			staged, err := project.StageAnalyzeInput(ctx, root, filepath.Join(t.TempDir(), "snapshot"), project.SourceOptions{Offline: true})
			if err != nil {
				t.Fatal(err)
			}
			analysis, _, _, configured := emitInputs(t)
			analysis.Snapshot, analysis.Build, analysis.Limits = staged.Manifest, staged.Build, staged.Manifest.Limits
			analysis.InputDigest, err = protocol.AnalyzeInputDigest(analysis.Snapshot, analysis.Build)
			if err != nil {
				t.Fatal(err)
			}
			var input bytes.Buffer
			if err := protocol.WriteFrame(&input, analysis); err != nil {
				t.Fatal(err)
			}
			command := exec.CommandContext(ctx, compiler)
			command.Stdin = &input
			output, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("compiler analyze: %v\n%s", err, output)
			}
			var response protocol.AnalyzeResponse
			frame := bytes.NewReader(output)
			if err := protocol.ReadFrame(frame, &response); err != nil || frame.Len() != 0 {
				t.Fatalf("compiler frame: %v, remaining %d", err, frame.Len())
			}
			if err := protocol.ValidateAnalyzeResponse(analysis, response); err != nil {
				t.Fatal(err)
			}
			assignment := project.Assignment{MemberID: "accounts.user/v1", Resource: "database.primary", Access: "access.generated"}
			if test.noAccess {
				assignment.Access = ""
			}
			request, err := project.PrepareEmitRequest("example.com/app", analysis, response, []project.Assignment{assignment}, configured)
			if test.packageName == "main" && !test.noAccess && !test.external && response.Status == protocol.StatusRejected {
				var rejected *project.EmitAnalysisError
				if !errors.As(err, &rejected) || request.Schema != "" || len(rejected.Diagnostics) != 1 || rejected.Diagnostics[0].Code != analyzer.CodeAccessContractMismatch {
					t.Fatalf("command contract diagnostics lost: %#v, %v", response, err)
				}
				return
			}
			if err != nil || response.Status != protocol.StatusSucceeded {
				t.Fatalf("importable analysis = %#v, %v", response, err)
			}
			emitted := protocol.HandleEmit(request)
			if err := protocol.ValidateEmitResponse(request, emitted); err != nil || emitted.Status != protocol.StatusSucceeded {
				t.Fatalf("importable emission = %#v, %v", emitted, err)
			}
			for _, artifact := range emitted.Output.Artifacts {
				writeProjectFile(t, root, artifact.Path, string(artifact.Bytes))
			}
			args := []string{"build", "-mod=mod", "./dataaccess/..."}
			if test.noAccess {
				for _, artifact := range emitted.Output.Artifacts {
					if strings.HasSuffix(artifact.Path, ".go") {
						t.Fatal("NoAccess command emitted an access provider")
					}
				}
				args = []string{"build", "-mod=mod", "-o", filepath.Join(t.TempDir(), "command"), "./model"}
			}
			command = exec.CommandContext(ctx, "go", args...)
			command.Dir = root
			command.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOSUMDB=off")
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("accepted %s contract generated unusable Go: %v\n%s", test.packageName, err, output)
			}
			if test.packageName == "main" && !test.noAccess && !test.external {
				t.Fatal("command contract reached successful emission")
			}
		})
	}
}
