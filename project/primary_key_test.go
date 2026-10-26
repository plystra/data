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

func TestPublicCompilerRejectsMultiplePrimaryKeys(t *testing.T) {
	testPublicCompilerKeyDeclarations(t, "")
}

func TestPublicCompilerRejectsRepeatedKeyColumns(t *testing.T) {
	for _, kind := range []string{"primary-key", "unique"} {
		t.Run(kind, func(t *testing.T) {
			testPublicCompilerKeyDeclarations(t, kind)
		})
	}
}

func testPublicCompilerKeyDeclarations(t *testing.T, repeatedKind string) {
	t.Helper()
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
	for _, frozen := range []bool{false, true} {
		for _, valid := range []bool{false, true} {
			t.Run(fmt.Sprintf("snapshot=%t/valid=%t", frozen, valid), func(t *testing.T) {
				kind := "primary-key"
				if valid {
					kind = "unique"
				}
				table := fmt.Sprintf(`{ID:"records",Columns:[]declaration.Column{{ID:"id",Type:"int64"},{ID:"other",Type:"int64"}},Constraints:[]declaration.Constraint{{ID:"records-key",Kind:"primary-key",Columns:[]string{"other","id"}},{ID:"other-key",Kind:%q,Columns:[]string{"other"}}}}`, kind)
				keySQL := []string{`PRIMARY KEY ("other", "id")`, `UNIQUE ("other")`}
				if repeatedKind != "" {
					columns := `"other","id","other"`
					if valid {
						columns = `"other","id"`
					}
					table = fmt.Sprintf(`{ID:"records",Columns:[]declaration.Column{{ID:"id",Type:"int64"},{ID:"other",Type:"int64"}},Constraints:[]declaration.Constraint{{ID:"records-key",Kind:%q,Columns:[]string{%s}}}}`, repeatedKind, columns)
					keySQL = []string{`PRIMARY KEY ("other", "id")`}
					if repeatedKind == "unique" {
						keySQL = []string{`UNIQUE ("other", "id")`}
					}
				}
				body := "Tables:[]declaration.Table{" + table + "}"
				if frozen {
					body = `Migrations:[]declaration.Migration{{ID:"initial",Version:1,Snapshot:[]declaration.MigrationSchema{{Namespace:"keys",Tables:[]declaration.Table{` + table + `}}},Operations:[]declaration.MigrationOperation{{Kind:"create-table",Table:declaration.Ref{Symbol:"records"}}}}}`
				}
				root := t.TempDir()
				writeProjectFile(t, root, "go.mod", fmt.Sprintf("module example.com/app\ngo 1.26\nrequire github.com/plystra/data v0.0.0\nreplace github.com/plystra/data => %q\n", filepath.ToSlash(dataRoot)))
				writeProjectFile(t, root, "plystra.yaml", "project: app\n")
				writeProjectFile(t, root, "model/member.go", `package model
import "github.com/plystra/data/declaration"
//plystra:data keys.records/v1
var Records = declaration.Member[declaration.NoAccess]{Namespace:"keys",`+body+`}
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
				exchange(t, analysis, &analyzed)
				if err := protocol.ValidateAnalyzeResponse(analysis, analyzed); err != nil {
					t.Fatal(err)
				}
				request, err := project.PrepareEmitRequest("example.com/app", analysis, analyzed, []project.Assignment{{MemberID: "keys.records/v1", Resource: "database.primary"}}, configured)
				if !valid {
					var rejected *project.EmitAnalysisError
					if analyzed.Status != protocol.StatusRejected || analyzed.Output.Valid || len(analyzed.Diagnostics) != 1 || !errors.As(err, &rejected) || request.Schema != "" {
						t.Fatalf("invalid keys reached emission: %#v, %v", analyzed, err)
					}
					diagnostic := analyzed.Diagnostics[0]
					if diagnostic.Code != analyzer.CodeInvalidRootShape || diagnostic.MemberID != "keys.records/v1" || diagnostic.Symbol != "Records" || diagnostic.Span.StartLine == 0 || diagnostic.Action == "" {
						t.Fatalf("declaration rejection lost source context: %#v", diagnostic)
					}
					return
				}
				if err != nil || analyzed.Status != protocol.StatusSucceeded {
					t.Fatalf("valid primary and unique keys rejected: %v, %v", analyzed.Diagnostics, err)
				}
				var emitted protocol.EmitResponse
				exchange(t, request, &emitted)
				if err := protocol.ValidateEmitResponse(request, emitted); err != nil || emitted.Status != protocol.StatusSucceeded {
					t.Fatalf("valid key emission: %v, %v", emitted.Diagnostics, err)
				}
				found := false
				for _, artifact := range emitted.Output.Artifacts {
					if strings.HasSuffix(artifact.Path, ".sql") {
						matches := true
						for _, key := range keySQL {
							matches = matches && strings.Contains(string(artifact.Bytes), key)
						}
						found = found || matches
					}
				}
				if !found {
					t.Fatal("public emission lost composite-key order or unique constraint")
				}
			})
		}
	}
}
