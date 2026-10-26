//go:build integration

package compiler_test

import (
	"os"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestGeneratedRevisionGuardPostgres(t *testing.T) {
	if os.Getenv("PLYSTRA_RUN_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set PLYSTRA_RUN_POSTGRES_INTEGRATION=1 for disposable PostgreSQL tests")
	}
	directory, analysis, response := analyzeQuerySourceFixture(t, "testdata/revision-guard", "revision-guard", "example.com/revisionfixture", "", "")
	emitted := emitAggregateAccess(t, revisionGuardEmitRequest(t, analysis, response))
	writeAggregateArtifacts(t, directory, emitted)
	consumer, err := os.ReadFile("testdata/revision-guard/provider_integration_test.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	writeAggregateFile(t, directory, "checks/provider_integration_test.go", consumer)
	found := 0
	for _, artifact := range emitted.Output.Artifacts {
		if artifact.Query != nil && artifact.Query.ID == "advance" {
			writeAggregateFile(t, directory, "checks/guard.sql", artifact.Bytes)
			found++
		}
		if artifact.Query != nil && artifact.Query.ID == "claim" {
			writeAggregateFile(t, directory, "checks/claim.sql", artifact.Bytes)
			found++
		}
	}
	if found != 2 {
		t.Fatal("missing compiled revision or availability guard for contention coordination")
	}
	members := aggregateSchemaMembers(response.Output.Roots)
	for i := range members {
		member := &members[i]
		operations := make([]declaration.MigrationOperation, len(member.Model.Tables))
		for j, table := range member.Model.Tables {
			operations[j] = declaration.MigrationOperation{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: table.ID}}
		}
		member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
			Snapshot: []declaration.MigrationSchema{{Namespace: member.Model.Namespace, Tables: member.Model.Tables}}, Operations: operations,
		}}
	}
	artifacts, err := compiler.CompileMigrations(members, "compiler/revision-guard", compiler.MigrationHistory{})
	if err != nil {
		t.Fatal(err)
	}
	for _, race := range []bool{false, true} {
		name := "normal"
		if race {
			name = "race"
		}
		t.Run(name, func(t *testing.T) {
			ctx, backend := checkDatabase(t)
			applyChecks(t, ctx, backend, artifacts)
			args := []string{"test", "-mod=mod", "-tags=integration"}
			if race {
				args = append(args, "-race")
			}
			args = append(args, "./checks", "-run", "^TestGeneratedRevisionGuard$", "-count=1", "-timeout=60s")
			runAccessFixture(t, directory, args...)
		})
	}
}
