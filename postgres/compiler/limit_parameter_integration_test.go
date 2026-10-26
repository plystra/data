//go:build integration

package compiler_test

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/database"
	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestGeneratedParameterLimitPostgres(t *testing.T) {
	if os.Getenv("PLYSTRA_RUN_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set PLYSTRA_RUN_POSTGRES_INTEGRATION=1 for disposable PostgreSQL tests")
	}
	directory, analysis, response := analyzeParameterLimit(t, "", "")
	emitted := emitAggregateAccess(t, parameterLimitEmitRequest(t, analysis, response))
	writeAggregateArtifacts(t, directory, emitted)
	consumer, err := os.ReadFile("testdata/limit-parameter/provider_integration_test.go.txt")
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
			args = append(args, "./checks", "-run", "^TestGeneratedParameterLimit$", "-count=1", "-timeout=60s")
			runAccessFixture(t, directory, args...)
		})
	}
}

func parameterLimitMembers(roots []analyzer.Root) []compiler.SchemaMember {
	members := make([]compiler.SchemaMember, len(roots))
	for i, root := range roots {
		members[i] = compiler.SchemaMember{MemberID: root.MemberID, Resource: "database.primary", Model: root.Model}
	}
	return members
}

func parameterLimitSeed(t *testing.T, members []compiler.SchemaMember) database.Plan {
	t.Helper()
	var member compiler.SchemaMember
	for _, candidate := range members {
		if candidate.MemberID == "catalog.member/v1" {
			member = candidate
		}
	}
	for i, category := range []string{"a", "a", "b", "c", "c"} {
		member.Model.Queries = append(member.Model.Queries, declaration.Query{
			ID: fmt.Sprintf("seed-%d", i), Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "records"},
			Assignments: []declaration.Assignment{{Column: "id", Value: declaration.Int64(int64(i + 1))}, {Column: "category", Value: declaration.String(category)}},
		})
	}
	queries, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil {
		t.Fatal(err)
	}
	plan := database.Plan{}
	for i, query := range queries {
		plan.Statements = append(plan.Statements, database.Statement{ID: fmt.Sprintf("seed-%d", i), SQL: query.SQL, Affected: database.ExactAffectedRows(1)})
	}
	if err := plan.Validate(); err != nil {
		t.Fatal(err)
	}
	return plan
}
