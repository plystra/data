//go:build integration

package compiler_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/plystra/data/database"
	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestGeneratedAccessSplitPackagesPostgres(t *testing.T) {
	if os.Getenv("PLYSTRA_RUN_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set PLYSTRA_RUN_POSTGRES_INTEGRATION=1 for disposable PostgreSQL tests")
	}
	directory, response, emitted := splitAccessFixture(t, "", "")
	writeAggregateArtifacts(t, directory, emitted)
	consumer, err := os.ReadFile("testdata/split-access/provider_integration_test.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	writeAggregateFile(t, directory, "checks/provider_integration_test.go", consumer)
	member := aggregateSchemaMembers(response.Output.Roots)[0]
	member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
		Snapshot:   []declaration.MigrationSchema{{Namespace: member.Model.Namespace, Tables: member.Model.Tables}},
		Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "entries"}}},
	}}
	artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/check", compiler.MigrationHistory{})
	if err != nil {
		t.Fatal(err)
	}
	seed := member
	seed.Model.Queries = nil
	for index := range 2 {
		assignments := []declaration.Assignment{{Column: "id", Value: declaration.Int64(int64(index + 1))}}
		if index == 0 {
			assignments = append(assignments, declaration.Assignment{Column: "note", Value: declaration.String("")})
		}
		seed.Model.Queries = append(seed.Model.Queries, declaration.Query{ID: fmt.Sprintf("seed-%d", index), Operation: declaration.OperationInsert,
			Table: declaration.Ref{Symbol: "entries"}, Assignments: assignments,
		})
	}
	queries, err := compiler.CompileQueries([]compiler.SchemaMember{seed})
	if err != nil {
		t.Fatal(err)
	}
	plan := database.Plan{}
	for index, query := range queries {
		plan.Statements = append(plan.Statements, database.Statement{ID: fmt.Sprintf("seed-%d", index), SQL: query.SQL, Affected: database.ExactAffectedRows(1)})
	}
	for _, race := range []bool{false, true} {
		name := "normal"
		if race {
			name = "race"
		}
		t.Run(name, func(t *testing.T) {
			ctx, backend := checkDatabase(t)
			applyChecks(t, ctx, backend, artifacts)
			if _, err := backend.Exec(ctx, plan); err != nil {
				t.Fatal("compiled setup inserts failed", err)
			}
			args := []string{"test", "-mod=mod", "-tags=integration"}
			if race {
				args = append(args, "-race")
			}
			args = append(args, "./checks", "-run", "^TestGeneratedSplitPackageAccess$", "-count=1", "-timeout=60s")
			runAccessFixture(t, directory, args...)
		})
	}
}
