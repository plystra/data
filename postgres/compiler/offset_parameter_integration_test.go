//go:build integration

package compiler_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestGeneratedParameterOffsetPostgres(t *testing.T) {
	if os.Getenv("PLYSTRA_RUN_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set PLYSTRA_RUN_POSTGRES_INTEGRATION=1 for disposable PostgreSQL tests")
	}
	directory, analysis, response := analyzeParameterOffset(t, "", "")
	emitted := emitAggregateAccess(t, parameterOffsetEmitRequest(t, analysis, response))
	writeAggregateArtifacts(t, directory, emitted)
	consumer, err := os.ReadFile("testdata/offset-parameter/provider_integration_test.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	writeAggregateFile(t, directory, "checks/provider_integration_test.go", consumer)
	members := parameterLimitMembers(response.Output.Roots)
	seed, err := json.Marshal(parameterLimitSeed(t, members))
	if err != nil {
		t.Fatal(err)
	}
	writeAggregateFile(t, directory, "checks/seed.json", seed)
	for i := range members {
		member := &members[i]
		member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
			Snapshot:   []declaration.MigrationSchema{{Namespace: member.Model.Namespace, Tables: member.Model.Tables}},
			Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: member.Model.Tables[0].ID}}},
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
			args = append(args, "./checks", "-run", "^TestGeneratedParameterOffset$", "-count=1", "-timeout=60s")
			runAccessFixture(t, directory, args...)
		})
	}
}
