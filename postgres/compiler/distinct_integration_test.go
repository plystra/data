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

func TestGeneratedDistinctPostgres(t *testing.T) {
	if os.Getenv("PLYSTRA_RUN_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set PLYSTRA_RUN_POSTGRES_INTEGRATION=1 for disposable PostgreSQL tests")
	}
	directory, analysis, response := analyzeImportedQueryFixture(t, "distinct-pages", "example.com/distinctfixture", "", "")
	writeAggregateArtifacts(t, directory, emitAggregateAccess(t, distinctEmitRequest(t, analysis, response)))
	consumer, err := os.ReadFile("testdata/distinct-pages/provider_integration_test.go.txt")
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
	seed := distinctSeed(t, member)
	for _, race := range []bool{false, true} {
		name := "normal"
		if race {
			name = "race"
		}
		t.Run(name, func(t *testing.T) {
			ctx, backend := checkDatabase(t)
			applyChecks(t, ctx, backend, artifacts)
			if _, err := backend.Exec(ctx, seed); err != nil {
				t.Fatalf("compiled DISTINCT seed failed: %v", err)
			}
			args := []string{"test", "-mod=mod", "-tags=integration"}
			if race {
				args = append(args, "-race")
			}
			args = append(args, "./checks", "-run", "^TestGeneratedDistinct$", "-count=1", "-timeout=60s")
			runAccessFixture(t, directory, args...)
		})
	}
}

func distinctSeed(t *testing.T, member compiler.SchemaMember) database.Plan {
	t.Helper()
	for i, title := range []string{"same", "same", "", "tail", "", "", "tail"} {
		space := "a"
		if i == 3 {
			space = "b"
		}
		query := declaration.Query{ID: fmt.Sprintf("record-%d", i+1), Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "records"}, Assignments: []declaration.Assignment{
			{Column: "id", Value: declaration.Int64(int64(i + 1))}, {Column: "space", Value: declaration.String(space)},
		}}
		if i != 2 && i != 5 {
			query.Assignments = append(query.Assignments, declaration.Assignment{Column: "title", Value: declaration.String(title)})
		}
		member.Model.Queries = append(member.Model.Queries, query)
	}
	for i, link := range []struct {
		id   int64
		path string
	}{{1, "/root"}, {1, "/root/g1"}, {1, "/root/g2"}, {1, "/root/g1"}, {2, "/root/g1"}, {3, "/root/g2"}, {4, "/root/g1"}, {5, "/sibling"}, {6, "/root-other"}} {
		member.Model.Queries = append(member.Model.Queries, declaration.Query{ID: fmt.Sprintf("link-%d", i), Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "links"}, Assignments: []declaration.Assignment{
			{Column: "record-id", Value: declaration.Int64(link.id)}, {Column: "path", Value: declaration.String(link.path)},
		}})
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
