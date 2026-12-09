//go:build integration

package project_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/database"
	"github.com/plystra/data/postgres"
	"github.com/plystra/data/postgres/compiler"
	"github.com/plystra/data/project"
	"github.com/plystra/data/protocol"
	"github.com/plystra/kernel/configuration"
)

func TestGeneratedUpdatePreservesAppliedMigrationPostgres(t *testing.T) {
	backend := generatedUpdateDatabase(t)
	root := t.TempDir()
	initial := migrationUpdatePlan(t, nil)
	if _, err := project.InstallGenerated(t.Context(), root, initial, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	first := installedMigrationArtifacts(t, root)
	if len(first) != 1 {
		t.Fatal("missing initial migration")
	}
	before, err := backend.MigrationPlan(t.Context(), first[0].Definition.Compiler, first)
	if err != nil || len(before.Pending) != 1 || len(before.Applied) != 0 {
		t.Fatalf("initial plan: %#v, %v", before, err)
	}
	applied, err := backend.ApplyMigrations(t.Context(), first[0].Definition.Compiler, before.PlanDigest, first)
	if err != nil || len(applied.Applied) != 1 {
		t.Fatalf("initial apply: %#v, %v", applied, err)
	}
	initialHistory := applied.Applied[0]
	seedSQL, err := os.ReadFile(filepath.Join(root, "dataaccess/database.primary/queries/accounts.user/v1/seed.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backend.Exec(t.Context(), database.Plan{Statements: []database.Statement{{ID: "seed", SQL: string(seedSQL), Args: []database.Argument{database.Int64Argument(71)}, Cardinality: database.CardinalityNone, Affected: database.ExactAffectedRows(1)}}}); err != nil {
		t.Fatal(err)
	}
	updated := migrationUpdatePlan(t, first)
	if _, err := project.InstallGenerated(t.Context(), root, updated, func(context.Context) error { return project.CheckGenerated(t.Context(), root, initial) }); err != nil {
		t.Fatal(err)
	}
	retained := installedMigrationArtifacts(t, root)
	var original *postgres.Artifact
	for i := range retained {
		if retained[i].Definition.Identity.Name == "create-users" {
			original = &retained[i]
		}
	}
	if len(retained) != 2 || original == nil || !reflect.DeepEqual(*original, first[0]) {
		t.Fatal("installed migration was deleted, rewritten or relabeled")
	}
	currentCompiler := ""
	for _, artifact := range retained {
		if artifact.Definition.Identity.Name == "add-label" {
			currentCompiler = artifact.Definition.Compiler
		}
	}
	if currentCompiler == "" || currentCompiler == first[0].Definition.Compiler {
		t.Fatal("upgrade fixture did not change compiler identity")
	}
	pending, err := backend.MigrationPlan(t.Context(), currentCompiler, retained)
	if err != nil || len(pending.Applied) != 1 || pending.Applied[0] != initialHistory || len(pending.Pending) != 1 || pending.Pending[0].Identity.Name != "add-label" {
		t.Fatalf("upgrade plan: %#v, %v", pending, err)
	}
	final, err := backend.ApplyMigrations(t.Context(), currentCompiler, pending.PlanDigest, retained)
	if err != nil || len(final.Pending) != 0 || len(final.Applied) != 2 || final.Applied[0] != initialHistory {
		t.Fatalf("upgrade apply: %#v, %v", final, err)
	}
	query, err := os.ReadFile(filepath.Join(root, "dataaccess/database.primary/queries/accounts.user/v1/browse.sql"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := backend.Exec(t.Context(), database.Plan{Statements: []database.Statement{{ID: "browse", SQL: string(query), ReturnsRows: true, Cardinality: database.CardinalityMany, ResultColumns: []database.ResultColumn{{Kind: database.ValueInt64}}}}})
	if err != nil || len(result.Statements) != 1 || len(result.Statements[0].Rows) != 1 || result.Statements[0].Rows[0][0].Int64 != 71 {
		t.Fatalf("updated query lost existing row: %#v, %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(root, "dataaccess/database.primary/queries/accounts.user/v1/read.sql")); !os.IsNotExist(err) {
		t.Fatal("obsolete query remains")
	}
	if err := project.CheckGenerated(t.Context(), root, updated); err != nil {
		t.Fatal(err)
	}
	assertNoStage(t, root)
}

func TestGeneratedUpdateRejectsDroppingOrRelabelingMigrations(t *testing.T) {
	initial := migrationUpdatePlan(t, nil)
	for _, change := range []string{"removed", "SQL rewritten", "compiler relabeled"} {
		t.Run(change, func(t *testing.T) {
			root := t.TempDir()
			writeGeneratedFixture(t, root, initial)
			retained := installedMigrationArtifacts(t, root)
			var next project.EmitPlan
			if change == "removed" {
				analysis, analyzed, _, configured := emitInputs(t)
				request, err := project.PrepareEmitRequest("example.com/app", analysis, analyzed, nil, configured)
				if err != nil {
					t.Fatal(err)
				}
				next = project.EmitPlan{Request: request, Response: protocol.HandleEmit(request)}
			} else {
				if change == "SQL rewritten" {
					retained[0].SQL += "-- rewritten\n"
					retained[0].Definition.ArtifactDigest = compiler.DigestSQL(retained[0].SQL)
				} else {
					retained[0].Definition.Compiler = "relabeled/compiler"
				}
				next = migrationUpdatePlan(t, retained)
			}
			before := snapshotGenerated(t, root)
			result, err := project.InstallGenerated(t.Context(), root, next, func(context.Context) error { t.Fatal("changed migration reached recheck"); return nil })
			if !errors.Is(err, project.ErrGeneratedDrift) || result.Installed || !reflect.DeepEqual(before, snapshotGenerated(t, root)) {
				t.Fatalf("migration %s accepted: %#v, %v", change, result, err)
			}
			assertNoStage(t, root)
		})
	}
}

func migrationUpdatePlan(t *testing.T, retained []postgres.Artifact) project.EmitPlan {
	t.Helper()
	analysis, _, _, configured := emitInputs(t)
	declarations := `package declaration
type NoAccess struct{}
type Ref struct{Symbol string}
type Member[A any] struct{Namespace string;Tables []Table;Migrations []Migration;Queries []Query}
type Table struct{ID string;Columns []Column}
type Column struct{ID string;Type string;Nullable bool}
type Migration struct{ID string;Version uint64;Predecessors []Ref;Snapshot []MigrationSchema;Operations []MigrationOperation}
type MigrationSchema struct{Namespace string;Tables []Table}
type MigrationOperation struct{Kind string;Table Ref;Column Column}
type Query struct{ID string;Method string;Cardinality string;Operation string;Table Ref;Projection []Projection;Results []ResultField;Parameters []Parameter;Assignments []Assignment}
type Projection struct{Column string}
type ResultField struct{ID string;GoField string;Source string;Type string}
type Parameter struct{ID string;Type string}
type Assignment struct{Column string;Value Value}
type Value struct{Kind string;Set bool;Parameter string}
`
	const table = `declaration.Table{ID:"users",Columns:[]declaration.Column{{ID:"id",Type:"int64"}}}`
	const initial = `{ID:"create-users",Version:1,Snapshot:[]declaration.MigrationSchema{{Namespace:"accounts",Tables:[]declaration.Table{` + table + `}}},Operations:[]declaration.MigrationOperation{{Kind:"create-table",Table:declaration.Ref{Symbol:"users"}}}}`
	migrations := initial
	currentTable := table
	queryID := "read"
	analysis.Compiler.ModuleVersion = "v0.0.0-old"
	if len(retained) != 0 {
		queryID = "browse"
		analysis.Compiler.ModuleVersion = "v0.0.0-new"
		currentTable = strings.Replace(table, `{ID:"id",Type:"int64"}`, `{ID:"id",Type:"int64"},{ID:"label",Type:"string",Nullable:true}`, 1)
		migrations += `,{ID:"add-label",Version:2,Predecessors:[]declaration.Ref{{Symbol:"create-users"}},Snapshot:[]declaration.MigrationSchema{{Namespace:"accounts",Tables:[]declaration.Table{` + table + `}}},Operations:[]declaration.MigrationOperation{{Kind:"add-column",Table:declaration.Ref{Symbol:"users"},Column:declaration.Column{ID:"label",Type:"string",Nullable:true}}}}`
	}
	source := `package model
import("example.com/app/access";"github.com/plystra/data/declaration")
//plystra:data accounts.user/v1
var Accounts = declaration.Member[access.Resource]{Namespace:"accounts",Tables:[]declaration.Table{` + currentTable + `},Migrations:[]declaration.Migration{` + migrations + `},Queries:[]declaration.Query{
{ID:"` + queryID + `",Method:"Read",Cardinality:"many",Operation:"select",Table:declaration.Ref{Symbol:"users"},Projection:[]declaration.Projection{{Column:"id"}},Results:[]declaration.ResultField{{ID:"id",GoField:"ID",Source:"id",Type:"int64"}}},
{ID:"seed",Operation:"insert",Table:declaration.Ref{Symbol:"users"},Parameters:[]declaration.Parameter{{ID:"id",Type:"int64"}},Assignments:[]declaration.Assignment{{Column:"id",Value:declaration.Value{Kind:"int64",Set:true,Parameter:"id"}}}},}}
`
	snapshot, err := protocol.LoadSnapshot(analysis.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for i := range snapshot.Packages {
		item := &snapshot.Packages[i]
		if item.ImportPath == "github.com/plystra/data/declaration" {
			item.Files = []analyzer.SourceFile{{Path: "declaration.go", Content: []byte(declarations)}}
		}
		if item.ImportPath == "example.com/app/model" {
			item.Files = []analyzer.SourceFile{{Path: "model.go", Content: []byte(source)}}
		}
	}
	analysis.Snapshot, err = protocol.WriteSnapshot(filepath.Join(t.TempDir(), "source"), snapshot)
	if err != nil {
		t.Fatal(err)
	}
	analysis.InputDigest, err = protocol.AnalyzeInputDigest(analysis.Snapshot, analysis.Build)
	if err != nil {
		t.Fatal(err)
	}
	analyzed := protocol.HandleAnalyze(analysis)
	request, err := project.PrepareEmitRequest("example.com/app", analysis, analyzed, []project.Assignment{{MemberID: "accounts.user/v1", Resource: "database.primary", Access: "access.generated"}}, configured)
	if err != nil {
		t.Fatalf("migration source analysis: %v, %#v", err, analyzed.Diagnostics)
	}
	if len(retained) != 0 {
		request.MigrationHistory = []protocol.EmitMigrationHistory{{Resource: "database.primary", History: compiler.MigrationHistory{Artifacts: retained}}}
	}
	request.InputDigest, err = protocol.EmitInputDigest(request)
	if err != nil {
		t.Fatal(err)
	}
	emitted := protocol.HandleEmit(request)
	if emitted.Status != protocol.StatusSucceeded || protocol.ValidateEmitResponse(request, emitted) != nil {
		t.Fatalf("migration emit: %#v", emitted.Diagnostics)
	}
	return project.EmitPlan{Request: request, Response: emitted}
}

func installedMigrationArtifacts(t *testing.T, root string) []postgres.Artifact {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, "dataaccess/database.primary/manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := protocol.ParseInstanceManifest(content)
	if err != nil {
		t.Fatal(err)
	}
	var artifacts []postgres.Artifact
	for _, entry := range manifest.Artifacts {
		if entry.Migration == nil {
			continue
		}
		sql, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(entry.Path)))
		if err != nil {
			t.Fatal(err)
		}
		artifacts = append(artifacts, postgres.Artifact{Definition: *entry.Migration, SQL: string(sql)})
	}
	return artifacts
}

func generatedUpdateDatabase(t *testing.T) *postgres.Database {
	t.Helper()
	if os.Getenv("PLYSTRA_RUN_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set PLYSTRA_RUN_POSTGRES_INTEGRATION=1 for disposable PostgreSQL tests")
	}
	databaseURL := os.Getenv("PLYSTRA_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Fatal("PLYSTRA_TEST_DATABASE_URL is required")
	}
	admin, err := pgx.Connect(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	name := "plystra_generation_" + hex.EncodeToString(nonce[:])
	identifier := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(t.Context(), "CREATE DATABASE "+identifier); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP DATABASE "+identifier); err != nil {
			t.Errorf("remove test-owned database: %v", err)
		}
	})
	target, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatal("invalid test database URL")
	}
	target.Path = "/" + name
	query := target.Query()
	query.Del("dbname")
	target.RawQuery = query.Encode()
	t.Setenv("PLYSTRA_GENERATION_TEST_DATABASE_URL", target.String())
	resolver, err := configuration.NewResolver(configuration.ResolverOptions{MaximumValueBytes: 4096})
	if err != nil {
		t.Fatal(err)
	}
	reference, err := configuration.NewEnvironmentReference("PLYSTRA_GENERATION_TEST_DATABASE_URL")
	if err != nil {
		t.Fatal(err)
	}
	secret, err := resolver.Resolve(t.Context(), reference)
	if err != nil {
		t.Fatal(err)
	}
	backend, err := postgres.New(postgres.Config{URL: secret, MaxConnections: 2, HealthTimeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = backend.Stop(context.Background()) })
	if err := backend.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	return backend
}
