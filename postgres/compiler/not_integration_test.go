//go:build integration

package compiler_test

import (
	"os"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestGeneratedNotPostgres(t *testing.T) {
	if os.Getenv("PLYSTRA_RUN_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set PLYSTRA_RUN_POSTGRES_INTEGRATION=1 for disposable PostgreSQL tests")
	}
	directory, analysis, response := analyzeNot(t, "", "")
	writeAggregateArtifacts(t, directory, emitAggregateAccess(t, notEmitRequest(t, analysis, response)))
	consumer, err := os.ReadFile("testdata/predicate-not/provider_integration_test.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	writeAggregateFile(t, directory, "checks/provider_integration_test.go", consumer)
	var member compiler.SchemaMember
	for _, root := range response.Output.Roots {
		if root.MemberID == "catalog.member/v1" {
			member = compiler.SchemaMember{MemberID: root.MemberID, Resource: "database.primary", Model: root.Model}
		}
	}
	migration := declaration.Migration{ID: "initial", Version: 1, Snapshot: []declaration.MigrationSchema{{Namespace: member.Model.Namespace, Tables: member.Model.Tables}}}
	for _, table := range member.Model.Tables {
		migration.Operations = append(migration.Operations, declaration.MigrationOperation{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: table.ID}})
	}
	member.Model.Migrations = []declaration.Migration{migration}
	artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/check", compiler.MigrationHistory{})
	if err != nil {
		t.Fatal(err)
	}
	seed := textPrefixSeed(t, member)
	for _, race := range []bool{false, true} {
		name := "normal"
		if race {
			name = "race"
		}
		t.Run(name, func(t *testing.T) {
			ctx, backend := checkDatabase(t)
			applyChecks(t, ctx, backend, artifacts)
			if _, err := backend.Exec(ctx, seed); err != nil {
				t.Fatalf("compiled NOT seed failed: %v", err)
			}
			args := []string{"test", "-mod=mod", "-tags=integration"}
			if race {
				args = append(args, "-race")
			}
			args = append(args, "./checks", "-run", "^TestGeneratedNot$", "-count=1", "-timeout=60s")
			runAccessFixture(t, directory, args...)
		})
	}
}
