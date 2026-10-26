package project_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/project"
	"github.com/plystra/data/protocol"
)

func TestPublicCompilerEmitsLiteralPlanProvider(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dataRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	compiler := filepath.Join(t.TempDir(), "compiler.exe")
	build := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-o", compiler, "./cmd/plystra-data-compiler")
	build.Dir, build.Env = dataRoot, append(os.Environ(), "GOWORK=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build compiler: %v\n%s", err, output)
	}
	exchange := func(request, response any) {
		t.Helper()
		var input, output, stderr bytes.Buffer
		if err := protocol.WriteFrame(&input, request); err != nil {
			t.Fatal(err)
		}
		command := exec.CommandContext(ctx, compiler)
		command.Stdin, command.Stdout, command.Stderr = &input, &output, &stderr
		if err := command.Run(); err != nil || stderr.Len() != 0 {
			t.Fatalf("compiler: %v, %s", err, &stderr)
		}
		if err := protocol.ReadFrame(&output, response); err != nil || output.Len() != 0 {
			t.Fatalf("compiler frame: %v, trailing %d", err, output.Len())
		}
	}
	root := t.TempDir()
	writeProjectFile(t, root, "go.mod", fmt.Sprintf("module example.com/app\ngo 1.26\nrequire github.com/plystra/data v0.0.0\nreplace github.com/plystra/data => %q\n", filepath.ToSlash(dataRoot)))
	writeProjectFile(t, root, "plystra.yaml", "project: app\n")
	writeProjectFile(t, root, "model/member.go", `package model
import ("context"; "github.com/plystra/data/declaration")
//plystra:resource literals.access/v1
type Resource interface { Create(context.Context, Empty) (Row, error) }
type Empty struct{}
type Row struct { ID int64 }
//plystra:data literals.records/v1
var Records = declaration.Member[Resource]{Namespace:"literals",
Tables:[]declaration.Table{{ID:"records",Columns:[]declaration.Column{{ID:"id",Type:"int64"}}}},
Queries:[]declaration.Query{{ID:"insert",Operation:"insert",Table:declaration.Ref{Symbol:"records"},Parameters:[]declaration.Parameter{{ID:"id",Type:"int64"}},Assignments:[]declaration.Assignment{{Column:"id",Value:declaration.Value{Kind:"int64",Set:true,Parameter:"id"}}},Returning:[]declaration.Projection{{Column:"id"}},Results:[]declaration.ResultField{{ID:"id",Source:"id",Type:"int64"}}}},
Plans:[]declaration.Plan{{ID:"create",Method:"Create",Statements:[]declaration.PlanStatement{
{ID:"first",Query:declaration.Ref{Symbol:"insert"},Cardinality:"exactly_one",Affected:declaration.AffectedRows{Set:true,Min:1,Max:1},Bindings:[]declaration.PlanBinding{{Parameter:"id",Value:declaration.Value{Kind:"int64",Set:true,Int64:17}}}},
{ID:"second",Query:declaration.Ref{Symbol:"insert"},Cardinality:"exactly_one",Affected:declaration.AffectedRows{Set:true,Min:1,Max:1},Bindings:[]declaration.PlanBinding{{Parameter:"id",Value:declaration.Value{Kind:"int64",Set:true,Int64:18}}}},
},Outputs:[]declaration.PlanOutput{{Statement:"second",Result:"id",GoField:"ID"}}}}}
func init(){panic("authored initialization must not execute")}
`)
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
	var analyzed protocol.AnalyzeResponse
	exchange(analysis, &analyzed)
	if err := protocol.ValidateAnalyzeResponse(analysis, analyzed); err != nil || analyzed.Status != protocol.StatusSucceeded {
		t.Fatalf("literal analysis: %v, %v", analyzed.Diagnostics, err)
	}
	encoded, err := json.Marshal(analyzed)
	if err != nil {
		t.Fatal(err)
	}
	var forged protocol.AnalyzeResponse
	if err := json.Unmarshal(encoded, &forged); err != nil {
		t.Fatal(err)
	}
	forged.Output.Roots[0].Model.Plans[0].Statements[0].Bindings[0].Value.Int64 = 19
	forged.Output.Digest, err = analyzer.ResultDigest(forged.Output.Roots, forged.Diagnostics, forged.Truncated)
	if err != nil {
		t.Fatal(err)
	}
	forged.OutputDigest = forged.Output.Digest
	if err := protocol.ValidateAnalyzeResponse(analysis, forged); err == nil {
		t.Fatal("rehashing literal bypassed exact source replay")
	}
	request, err := project.PrepareEmitRequest("example.com/app", analysis, analyzed, []project.Assignment{{MemberID: "literals.records/v1", Resource: "database.primary", Access: "access.generated"}}, configured)
	if err != nil {
		t.Fatal(err)
	}
	var emitted protocol.EmitResponse
	exchange(request, &emitted)
	if err := protocol.ValidateEmitResponse(request, emitted); err != nil || emitted.Status != protocol.StatusSucceeded {
		t.Fatalf("literal emission: %v, %v", emitted.Diagnostics, err)
	}
	providerFound := false
	for _, artifact := range emitted.Output.Artifacts {
		writeProjectFile(t, root, artifact.Path, string(artifact.Bytes))
		if strings.HasSuffix(artifact.Path, "/provider.go") {
			providerFound = strings.Contains(string(artifact.Bytes), "db.Int64Argument(17)") && strings.Contains(string(artifact.Bytes), "db.Int64Argument(18)")
		}
	}
	if !providerFound {
		t.Fatal("public compiler lost statement literal values")
	}
	consumer := exec.CommandContext(ctx, "go", "build", "-mod=mod", "./...")
	consumer.Dir, consumer.Env = root, append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOSUMDB=off")
	if output, err := consumer.CombinedOutput(); err != nil {
		t.Fatalf("generated literal provider Go build: %v\n%s", err, output)
	}
}
