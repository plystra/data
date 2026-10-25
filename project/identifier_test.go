package project_test

import (
	"bytes"
	"context"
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

func TestPublicCompilerValidatesPhysicalNamesWithoutPartialArtifacts(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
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
	for _, test := range []string{"boundary", "long table", "long column", "long key", "long index", "table and index", "key and index", "long alias", "long added column"} {
		t.Run(test, func(t *testing.T) {
			table, column := strings.Repeat("t", 63), strings.Repeat("c", 63)
			key, index, alias := strings.Repeat("k", 63), strings.Repeat("i", 63), strings.Repeat("a", 63)
			switch test {
			case "long table":
				table += "t"
			case "long column":
				column += "c"
			case "long key":
				key += "k"
			case "long index":
				index += "i"
			case "table and index":
				index = table
			case "key and index":
				index = key
			case "long alias":
				alias += "a"
			}
			tableLiteral := fmt.Sprintf(`{ID:%q,Columns:[]declaration.Column{{ID:%q,Type:"int64"}},Constraints:[]declaration.Constraint{{ID:%q,Kind:"primary-key",Columns:[]string{%q}}},Indexes:[]declaration.Index{{ID:%q,Columns:[]string{%q}}}}`, table, column, key, column, index, column)
			operation := fmt.Sprintf(`{Kind:"create-table",Table:declaration.Ref{Symbol:%q}}`, table)
			if test == "long added column" {
				operation = fmt.Sprintf(`{Kind:"add-column",Table:declaration.Ref{Symbol:%q},Column:declaration.Column{ID:%q,Type:"int64",Nullable:true}}`, table, strings.Repeat("b", 64))
			}
			queryID, resultID, migrationID := strings.Repeat("q", 128), strings.Repeat("r", 128), strings.Repeat("m", 128)
			root := t.TempDir()
			writeProjectFile(t, root, "go.mod", fmt.Sprintf("module example.com/app\ngo 1.26\nrequire github.com/plystra/data v0.0.0\nreplace github.com/plystra/data => %q\n", filepath.ToSlash(dataRoot)))
			writeProjectFile(t, root, "plystra.yaml", "project: app\n")
			writeProjectFile(t, root, "model/access.go", `package model
import "context"
//plystra:resource names.access/v1
type Resource interface { Read(context.Context, Request) ([]Row, error) }
type Request struct{}
type Row struct { ID int64 }
`)
			writeProjectFile(t, root, "model/member.go", fmt.Sprintf(`package model
import "github.com/plystra/data/declaration"
//plystra:data names.records/v1
var Records = declaration.Member[Resource]{Namespace:"names",Tables:[]declaration.Table{%s},
Queries:[]declaration.Query{{ID:%q,Method:"Read",Cardinality:"many",Operation:"select",Table:declaration.Ref{Symbol:%q},Projection:[]declaration.Projection{{Column:%q,Alias:%q}},Results:[]declaration.ResultField{{ID:%q,GoField:"ID",Source:%q,Type:"int64"}}}},
Migrations:[]declaration.Migration{{ID:%q,Version:1,Snapshot:[]declaration.MigrationSchema{{Namespace:"names",Tables:[]declaration.Table{%s}}},Operations:[]declaration.MigrationOperation{%s}}}}
func init(){panic("authored initialization must not execute")}
`, tableLiteral, queryID, table, column, alias, resultID, alias, migrationID, tableLiteral, operation))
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
			if err := protocol.ValidateAnalyzeResponse(analysis, analyzed); err != nil || analyzed.Status != protocol.StatusSucceeded {
				t.Fatalf("logical declaration rejected: %v, %v", analyzed.Diagnostics, err)
			}
			request, err := project.PrepareEmitRequest("example.com/app", analysis, analyzed, []project.Assignment{{MemberID: "names.records/v1", Resource: "database.primary", Access: "access.generated"}}, configured)
			if err != nil {
				t.Fatal(err)
			}
			var emitted protocol.EmitResponse
			exchange(t, request, &emitted)
			if err := protocol.ValidateEmitResponse(request, emitted); err != nil {
				t.Fatal(err)
			}
			if test != "boundary" {
				if emitted.Status != protocol.StatusRejected || len(emitted.Output.Artifacts) != 0 || emitted.OutputDigest != "" || len(emitted.Diagnostics) != 1 || emitted.Diagnostics[0].Code != analyzer.CodeEmitBackend || emitted.Diagnostics[0].Action == "" {
					t.Fatalf("invalid physical name emitted artifacts or lost diagnostics: %#v", emitted)
				}
				return
			}
			if emitted.Status != protocol.StatusSucceeded {
				t.Fatalf("valid boundary rejected: %v", emitted.Diagnostics)
			}
			var schema, query, migration bool
			for _, artifact := range emitted.Output.Artifacts {
				writeProjectFile(t, root, artifact.Path, string(artifact.Bytes))
				schema = schema || strings.HasSuffix(artifact.Path, "schema/schema.sql")
				query = query || strings.HasSuffix(artifact.Path, "/"+queryID+".sql")
				migration = migration || strings.HasSuffix(artifact.Path, "/"+migrationID+".sql")
			}
			if !schema || !query || !migration {
				t.Fatal("boundary emission omitted schema or long logical query/migration IDs")
			}
			consumer := exec.CommandContext(ctx, "go", "build", "-mod=mod", "./dataaccess/...")
			consumer.Dir, consumer.Env = root, append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOSUMDB=off")
			if output, err := consumer.CombinedOutput(); err != nil {
				t.Fatalf("boundary provider failed Go build: %v\n%s", err, output)
			}
		})
	}
}
