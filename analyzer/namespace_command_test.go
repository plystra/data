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

func TestNamespaceCompilerCommandRejectsReservedSchemasBeforeEmission(t *testing.T) {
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
	for _, namespace := range []string{"pg_", "pg_records", "pg_catalog", "pg_temp", "pg_toast", "pg", "pgrecords", "app_pg", "pgx_records", "public"} {
		for _, location := range []string{"current", "frozen"} {
			t.Run(namespace+"/"+location, func(t *testing.T) {
				current, migrations := namespace, ""
				if location == "frozen" {
					current = "names"
					migrations = fmt.Sprintf(`,Migrations:[]declaration.Migration{{ID:"initial",Version:1,Snapshot:[]declaration.MigrationSchema{{Namespace:%q,Tables:[]declaration.Table{{ID:"records",Columns:[]declaration.Column{{ID:"id",Type:"int64"}}}}}},Operations:[]declaration.MigrationOperation{{Kind:"create-table",Table:declaration.Ref{Symbol:"records"}}}}}`, namespace)
				}
				source := fmt.Sprintf(`package model
import "github.com/plystra/data/declaration"
//plystra:data names.records/v1
var Records=declaration.Member[declaration.NoAccess]{Namespace:%q,Tables:[]declaration.Table{{ID:"records",Columns:[]declaration.Column{{ID:"id",Type:"int64"}}}}%s}
`, current, migrations)
				manifest, err := protocol.WriteSnapshot(filepath.Join(t.TempDir(), "source"), sourceSnapshot(source))
				if err != nil {
					t.Fatal(err)
				}
				analysis := protocol.AnalyzeRequest{Schema: protocol.AnalyzeSchema, Phase: protocol.AnalyzePhase, RequestID: "namespace-analyze", Compiler: identity,
					Build: protocol.BuildContext{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH}, Limits: manifest.Limits, Snapshot: manifest}
				analysis.InputDigest, err = protocol.AnalyzeInputDigest(manifest, analysis.Build)
				if err != nil {
					t.Fatal(err)
				}
				var analyzed protocol.AnalyzeResponse
				runCheckCompiler(t, ctx, binary, analysis, &analyzed)
				if err := protocol.ValidateAnalyzeResponse(analysis, analyzed); err != nil || analyzed.Status != protocol.StatusSucceeded {
					t.Fatalf("logical namespace analysis changed: %v, %v", analyzed.Diagnostics, err)
				}
				emit := protocol.EmitRequest{Schema: protocol.EmitSchema, Phase: protocol.EmitPhase, RequestID: "namespace-emit", Compiler: identity,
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
				if strings.HasPrefix(namespace, "pg_") {
					if emitted.Status != protocol.StatusRejected || len(emitted.Output.Artifacts) != 0 || len(emitted.Diagnostics) != 1 || emitted.Diagnostics[0].Code != analyzer.CodeEmitBackend {
						t.Fatalf("reserved namespace emitted artifacts: %#v", emitted)
					}
				} else if emitted.Status != protocol.StatusSucceeded || len(emitted.Output.Artifacts) == 0 {
					t.Fatalf("ordinary namespace rejected: %v", emitted.Diagnostics)
				}
			})
		}
	}
}
