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

func TestGeneratedPrefixReplacementPostgres(t *testing.T) {
	if os.Getenv("PLYSTRA_RUN_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set PLYSTRA_RUN_POSTGRES_INTEGRATION=1 for disposable PostgreSQL tests")
	}
	directory, analysis, response := analyzeImportedQueryFixture(t, "replace-prefix", "example.com/rewritefixture", "", "")
	writeAggregateArtifacts(t, directory, emitAggregateAccess(t, prefixReplacementEmitRequest(t, analysis, response)))
	consumer, err := os.ReadFile("testdata/replace-prefix/provider_integration_test.go.txt")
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
	seed := prefixReplacementSeed(t, member)
	for _, race := range []bool{false, true} {
		name := "normal"
		if race {
			name = "race"
		}
		t.Run(name, func(t *testing.T) {
			ctx, backend := checkDatabase(t)
			applyChecks(t, ctx, backend, artifacts)
			if _, err := backend.Exec(ctx, seed); err != nil {
				t.Fatalf("compiled replacement seed failed: %v", err)
			}
			args := []string{"test", "-mod=mod", "-tags=integration"}
			if race {
				args = append(args, "-race")
			}
			args = append(args, "./checks", "-run", "^TestGeneratedPrefixReplacement$", "-count=1", "-timeout=60s")
			runAccessFixture(t, directory, args...)
		})
	}
}

func prefixReplacementSeed(t *testing.T, member compiler.SchemaMember) database.Plan {
	t.Helper()
	paths := []string{"/root/", "/root/child/", "/root/deep/leaf/", "/root/other/", "/root-other/", "", "", "100%_\\'tail", "\u754c/\u00e9/path", "\u00e9/path", "e\u0301/path", "' OR TRUE --/x", "/root/fixed", "/source/suffix", "/rollback/original", "/ROOT/case", "100ABZtail", "text", "aa/aa/tail"}
	for i, path := range paths {
		space := "a"
		if i == 3 {
			space = "b"
		}
		query := declaration.Query{ID: fmt.Sprintf("node-%02d", i+1), Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "nodes"}, Assignments: []declaration.Assignment{
			{Column: "id", Value: declaration.Int64(int64(i + 1))}, {Column: "space", Value: declaration.String(space)}, {Column: "revision", Value: declaration.Int64(1)},
		}}
		if i != 5 {
			query.Assignments = append(query.Assignments, declaration.Assignment{Column: "path", Value: declaration.String(path)})
		}
		member.Model.Queries = append(member.Model.Queries, query)
	}
	member.Model.Queries = append(member.Model.Queries, declaration.Query{ID: "route", Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "routes"}, Assignments: []declaration.Assignment{
		{Column: "id", Value: declaration.Int64(14)}, {Column: "prefix", Value: declaration.String("/source/")}, {Column: "replacement", Value: declaration.String("/bound/")},
	}})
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
