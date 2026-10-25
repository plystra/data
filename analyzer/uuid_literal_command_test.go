package analyzer_test

import (
	"context"
	"encoding/base64"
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

func TestUUIDLiteralCompilerCommandAnalyzeAndEmit(t *testing.T) {
	invalid := strings.ReplaceAll(uuidLiteralSource, "01234567-89AB-CDEF-0123-456789ABCDEF", "0123456789abcdef0123456789abcdef")
	checkLiteralCompilerCommand(t, []analyzer.Snapshot{uuidLiteralSnapshot(uuidLiteralSource), uuidLiteralSnapshot(invalid)}, "'01234567-89ab-cdef-0123-456789abcdef'::uuid", "UUID")
}

func checkLiteralCompilerCommand(t *testing.T, snapshots []analyzer.Snapshot, literal, field string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	binary := filepath.Join(t.TempDir(), "data-compiler.exe")
	build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", binary, "../cmd/plystra-data-compiler")
	build.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOSUMDB=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build compiler: %v, %s", err, output)
	}
	identity := protocol.CompilerIdentity{ModulePath: protocol.ModulePath, ModuleVersion: "v0.0.0-test", ModuleChecksum: "h1:" + base64.StdEncoding.EncodeToString(make([]byte, 32)), ManifestDigest: "sha256:" + strings.Repeat("2", 64), CommandImportPath: protocol.CommandImportPath, AnalyzeProtocol: protocol.AnalyzeSchema, EmitProtocol: protocol.EmitSchema, DeclarationLanguage: protocol.DeclarationLanguage, GoToolchain: "go1.26"}
	buildContext := protocol.BuildContext{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH}
	for index, snapshot := range snapshots {
		invalid := index == 1
		manifest, err := protocol.WriteSnapshot(filepath.Join(t.TempDir(), "source"), snapshot)
		if err != nil {
			t.Fatal(err)
		}
		digest, err := protocol.AnalyzeInputDigest(manifest, buildContext)
		if err != nil {
			t.Fatal(err)
		}
		request := protocol.AnalyzeRequest{Schema: protocol.AnalyzeSchema, Phase: protocol.AnalyzePhase, RequestID: "uuid-analyze", Compiler: identity, Build: buildContext, Limits: snapshot.Limits, InputDigest: digest, Snapshot: manifest}
		var analyzed protocol.AnalyzeResponse
		runCheckCompiler(t, ctx, binary, request, &analyzed)
		if err := protocol.ValidateAnalyzeResponse(request, analyzed); err != nil {
			t.Fatal(err)
		}
		if invalid {
			if analyzed.Status != protocol.StatusRejected || analyzed.Output.Valid {
				t.Fatal("public compiler accepted malformed literal")
			}
			continue
		}
		if analyzed.Status != protocol.StatusSucceeded || !analyzed.Output.Valid {
			t.Fatalf("public literal analyze: %v", analyzed.Diagnostics)
		}
		emit := protocol.EmitRequest{Schema: protocol.EmitSchema, Phase: protocol.EmitPhase, RequestID: "uuid-emit", Compiler: identity, Build: buildContext, Analyze: analyzed.Output, AnalyzeDigest: analyzed.Output.Digest, FrozenModelDigest: "sha256:" + strings.Repeat("3", 64), Assignments: []protocol.EmitAssignment{{MemberID: "identities.records/v1", Resource: "database.primary", ResourceContract: "data.database/v1", Provider: "github.com/plystra/data/postgres.New", Backend: "postgres/v1", AllowedRoot: "dataaccess/database.primary"}}}
		emit.InputDigest, err = protocol.EmitInputDigest(emit)
		if err != nil {
			t.Fatal(err)
		}
		var emitted protocol.EmitResponse
		runCheckCompiler(t, ctx, binary, emit, &emitted)
		if emitted.Status != protocol.StatusSucceeded || protocol.ValidateEmitResponse(emit, emitted) != nil {
			t.Fatalf("public literal emit: %v", emitted.Diagnostics)
		}
		var schema, query, provider bool
		for _, artifact := range emitted.Output.Artifacts {
			text := string(artifact.Bytes)
			switch {
			case strings.HasSuffix(artifact.Path, "/schema.sql"):
				schema = strings.Contains(text, "DEFAULT "+literal)
			case strings.HasSuffix(artifact.Path, "/read.sql"):
				query = strings.Contains(text, `WHERE "id" = `+literal)
			case strings.HasSuffix(artifact.Path, "/provider.go"):
				provider = strings.Contains(text, literal) && strings.Contains(text, "."+field)
			}
		}
		if !schema || !query || !provider {
			t.Fatalf("public literal artifacts incomplete: schema=%t query=%t provider=%t", schema, query, provider)
		}
	}
}
