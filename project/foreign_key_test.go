package project_test

import (
	"bytes"
	"context"
	"errors"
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

func TestPublicCompilerRejectsInvalidForeignKeysWithoutArtifacts(t *testing.T) {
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
	exchange := func(t *testing.T, request, response any) {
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
	for _, test := range []struct {
		name, scalar string
		unique       bool
	}{
		{"ordinary index", "int64", false},
		{"unique index", "int64", true},
		{"different scalar", "bool", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			writeProjectFile(t, root, "go.mod", fmt.Sprintf("module example.com/app\ngo 1.26\nrequire github.com/plystra/data v0.0.0\nreplace github.com/plystra/data => %q\n", filepath.ToSlash(dataRoot)))
			writeProjectFile(t, root, "plystra.yaml", "project: app\n")
			writeProjectFile(t, root, "model/member.go", fmt.Sprintf(`package model
import "github.com/plystra/data/declaration"
//plystra:data parents.data/v1
var Parents = declaration.Member[declaration.NoAccess]{Namespace:"parents",Tables:[]declaration.Table{{ID:"parents",Columns:[]declaration.Column{{ID:"id",Type:"int64"}},Indexes:[]declaration.Index{{ID:"parent-key",Columns:[]string{"id"},Unique:%t}}}}}
//plystra:data children.data/v1
var Children = declaration.Member[declaration.NoAccess]{Namespace:"children",Imports:[]string{"parents.data/v1"},Tables:[]declaration.Table{{ID:"children",Columns:[]declaration.Column{{ID:"id",Type:%q}},Constraints:[]declaration.Constraint{{ID:"parent-ref",Kind:"foreign-key",Columns:[]string{"id"},ReferencedTable:declaration.Ref{Member:"parents.data/v1",Symbol:"parents"},ReferencedCols:[]string{"id"}}}}}}
func init(){panic("authored initialization must not execute")}
`, test.unique, test.scalar))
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
			exchange(t, analysis, &analyzed)
			if err := protocol.ValidateAnalyzeResponse(analysis, analyzed); err != nil {
				t.Fatalf("analyze: %v, %v", analyzed.Diagnostics, err)
			}
			assignments := []project.Assignment{{MemberID: "parents.data/v1", Resource: "database.primary"}, {MemberID: "children.data/v1", Resource: "database.primary"}}
			request, err := project.PrepareEmitRequest("example.com/app", analysis, analyzed, assignments, configured)
			if test.scalar != "int64" {
				var rejected *project.EmitAnalysisError
				if analyzed.Status != protocol.StatusRejected || analyzed.Output.Valid || len(analyzed.Diagnostics) != 1 || analyzed.Diagnostics[0].Code != analyzer.CodeTypeCheck || !errors.As(err, &rejected) || request.Schema != "" {
					t.Fatalf("invalid scalar reached emission or lost diagnostics: %#v, %v", analyzed, err)
				}
				return
			}
			if err != nil || analyzed.Status != protocol.StatusSucceeded {
				t.Fatal(err)
			}
			var emitted protocol.EmitResponse
			exchange(t, request, &emitted)
			if err := protocol.ValidateEmitResponse(request, emitted); err != nil {
				t.Fatal(err)
			}
			if !test.unique {
				if emitted.Status != protocol.StatusRejected || len(emitted.Output.Artifacts) != 0 || emitted.OutputDigest != "" || len(emitted.Diagnostics) != 1 || emitted.Diagnostics[0].Code != analyzer.CodeEmitBackend || emitted.Diagnostics[0].Action == "" {
					t.Fatalf("invalid backend emitted artifacts or lost diagnostics: %#v", emitted)
				}
				return
			}
			if emitted.Status != protocol.StatusSucceeded {
				t.Fatalf("valid indexed FK rejected: %v", emitted.Diagnostics)
			}
			var schema string
			for _, artifact := range emitted.Output.Artifacts {
				if strings.HasSuffix(artifact.Path, "schema/schema.sql") {
					schema = string(artifact.Bytes)
				}
			}
			index, foreignKey := strings.Index(schema, `CREATE UNIQUE INDEX "parent-key"`), strings.Index(schema, `ADD CONSTRAINT "parent-ref"`)
			if index < 0 || foreignKey < 0 || index > foreignKey {
				t.Fatal("public compiler emitted FK before target index")
			}
		})
	}
}
