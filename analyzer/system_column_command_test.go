package analyzer_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/protocol"
)

func TestSystemColumnCompilerCommandRejectsDefinitionsBeforeEmission(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	binary := filepath.Join(t.TempDir(), "data-compiler.exe")
	build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", binary, "../cmd/plystra-data-compiler")
	build.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOSUMDB=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build compiler command: %v, %s", err, output)
	}
	identity := protocol.CompilerIdentity{
		ModulePath: protocol.ModulePath, ModuleVersion: "v0.0.0-test", ModuleChecksum: "h1:" + base64.StdEncoding.EncodeToString(make([]byte, 32)),
		ManifestDigest: "sha256:" + strings.Repeat("2", 64), CommandImportPath: protocol.CommandImportPath,
		AnalyzeProtocol: protocol.AnalyzeSchema, EmitProtocol: protocol.EmitSchema, DeclarationLanguage: protocol.DeclarationLanguage, GoToolchain: runtime.Version(),
	}
	for _, name := range []string{"tableoid", "xmin", "cmin", "xmax", "cmax", "ctid", "oid", "xmin-value"} {
		for _, location := range []string{"current", "create", "add"} {
			t.Run(name+"/"+location, func(t *testing.T) {
				column := fmt.Sprintf(`{ID:%q,Type:"int64",Nullable:true}`, name)
				tables, migrations := `{ID:"id",Type:"int64"}`, ""
				if location == "current" {
					tables += "," + column
				} else {
					snapshotColumns := tables
					operation := `Kind:"create-table",Table:declaration.Ref{Symbol:"records"}`
					if location == "create" {
						snapshotColumns += "," + column
					} else {
						operation = `Kind:"add-column",Table:declaration.Ref{Symbol:"records"},Column:declaration.Column` + column
					}
					migrations = `,Migrations:[]declaration.Migration{{ID:"change",Version:1,Snapshot:[]declaration.MigrationSchema{{Namespace:"names",Tables:[]declaration.Table{{ID:"records",Columns:[]declaration.Column{` + snapshotColumns + `}}}}},Operations:[]declaration.MigrationOperation{{` + operation + `}}}}`
				}
				source := `package model
import "github.com/plystra/data/declaration"
//plystra:data names.records/v1
var Records=declaration.Member[declaration.NoAccess]{Namespace:"names",Tables:[]declaration.Table{{ID:"records",Columns:[]declaration.Column{` + tables + `}}}` + migrations + `}
`
				manifest, err := protocol.WriteSnapshot(filepath.Join(t.TempDir(), "source"), sourceSnapshot(source))
				if err != nil {
					t.Fatal(err)
				}
				analysis := protocol.AnalyzeRequest{Schema: protocol.AnalyzeSchema, Phase: protocol.AnalyzePhase, RequestID: "system-column-analyze", Compiler: identity,
					Build: protocol.BuildContext{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH}, Limits: manifest.Limits, Snapshot: manifest}
				analysis.InputDigest, err = protocol.AnalyzeInputDigest(manifest, analysis.Build)
				if err != nil {
					t.Fatal(err)
				}
				var analyzed protocol.AnalyzeResponse
				runCheckCompiler(t, ctx, binary, analysis, &analyzed)
				if err := protocol.ValidateAnalyzeResponse(analysis, analyzed); err != nil || analyzed.Status != protocol.StatusSucceeded {
					t.Fatalf("logical system-name analysis changed: %v, %v", analyzed.Diagnostics, err)
				}
				emit := protocol.EmitRequest{Schema: protocol.EmitSchema, Phase: protocol.EmitPhase, RequestID: "system-column-emit", Compiler: identity,
					Build: analysis.Build, Analyze: analyzed.Output, AnalyzeDigest: analyzed.Output.Digest, FrozenModelDigest: "sha256:" + strings.Repeat("3", 64),
					Assignments: []protocol.EmitAssignment{{MemberID: "names.records/v1", Resource: "database.primary", ResourceContract: "data.database/v1",
						Provider: "github.com/plystra/data/postgres.New", Backend: "postgres/v1", AllowedRoot: "dataaccess/database.primary"}},
				}
				emit.InputDigest, err = protocol.EmitInputDigest(emit)
				if err != nil {
					t.Fatal(err)
				}
				var emitted protocol.EmitResponse
				runCheckCompiler(t, ctx, binary, emit, &emitted)
				if err := protocol.ValidateEmitResponse(emit, emitted); err != nil {
					t.Fatal(err)
				}
				if name == "oid" || name == "xmin-value" {
					if emitted.Status != protocol.StatusSucceeded || len(emitted.Output.Artifacts) == 0 {
						t.Fatalf("ordinary column rejected: %v", emitted.Diagnostics)
					}
				} else if emitted.Status != protocol.StatusRejected || len(emitted.Output.Artifacts) != 0 || len(emitted.Diagnostics) != 1 || emitted.Diagnostics[0].Code != analyzer.CodeEmitBackend {
					t.Fatalf("invalid system column emitted artifacts: %#v", emitted)
				}
			})
		}
	}
}
