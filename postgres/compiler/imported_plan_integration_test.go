//go:build integration

package compiler_test

import (
	"os"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestGeneratedImportedPlanPostgres(t *testing.T) {
	if os.Getenv("PLYSTRA_RUN_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set PLYSTRA_RUN_POSTGRES_INTEGRATION=1 for disposable PostgreSQL tests")
	}
	directory, analysis, response := analyzeImportedPlan(t, "", "", "")
	emitted := emitAggregateAccess(t, importedPlanEmitRequest(t, analysis, response))
	writeImportedPlanArtifacts(t, directory, emitted)
	for _, name := range []string{"provider_integration_test.go", "commit_loss_test.go"} {
		consumer, err := os.ReadFile("testdata/imported-plan/" + name + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		writeAggregateFile(t, directory, "checks/"+name, consumer)
	}
	members := importedPlanMembers(response.Output.Roots)
	for i := range members {
		member := &members[i]
		var operations []declaration.MigrationOperation
		for _, table := range member.Model.Tables {
			operations = append(operations, declaration.MigrationOperation{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: table.ID}})
		}
		member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
			Snapshot:   []declaration.MigrationSchema{{Namespace: member.Model.Namespace, Tables: member.Model.Tables}},
			Operations: operations,
		}}
	}
	artifacts, err := compiler.CompileMigrations(members, "compiler/check", compiler.MigrationHistory{})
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
			args = append(args, "./checks", "-run", "^TestGeneratedImportedPlan$", "-count=1", "-timeout=60s")
			runAccessFixture(t, directory, args...)
		})
	}
}
