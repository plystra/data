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

func TestGeneratedTextPrefixPostgres(t *testing.T) {
	if os.Getenv("PLYSTRA_RUN_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set PLYSTRA_RUN_POSTGRES_INTEGRATION=1 for disposable PostgreSQL tests")
	}
	directory, analysis, response := analyzeTextPrefix(t, "", "")
	writeAggregateArtifacts(t, directory, emitAggregateAccess(t, textPrefixEmitRequest(t, analysis, response)))
	consumer, err := os.ReadFile("testdata/text-prefix/provider_integration_test.go.txt")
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
				t.Fatalf("compiled prefix seed failed: %v", err)
			}
			args := []string{"test", "-mod=mod", "-tags=integration"}
			if race {
				args = append(args, "-race")
			}
			args = append(args, "./checks", "-run", "^TestGeneratedTextPrefix$", "-count=1", "-timeout=60s")
			runAccessFixture(t, directory, args...)
		})
	}
}

func textPrefixSeed(t *testing.T, member compiler.SchemaMember) database.Plan {
	t.Helper()
	paths := []string{"/root", "/root/child", "/root/child/grand", "/sibling", "/root-other", "/root/child", "100%_\\'child", "100ABZchild", "\u754c/\u4e00", "", "", "\u00e9/a", "e\u0301/b", "\\tail", "' OR TRUE --/x"}
	for i, path := range paths {
		space := "a"
		if i == 5 {
			space = "b"
		}
		query := declaration.Query{ID: fmt.Sprintf("node-%02d", i+1), Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "nodes"}, Assignments: []declaration.Assignment{
			{Column: "id", Value: declaration.Int64(int64(i + 1))}, {Column: "space", Value: declaration.String(space)},
		}}
		if i != 10 {
			query.Assignments = append(query.Assignments, declaration.Assignment{Column: "path", Value: declaration.String(path)})
		}
		member.Model.Queries = append(member.Model.Queries, query)
	}
	for i, row := range []struct {
		id    int64
		label string
	}{{2, "team%_\\tag"}, {3, "teamXXtag"}, {6, "team%_\\tag"}, {11, ""}} {
		member.Model.Queries = append(member.Model.Queries, declaration.Query{ID: fmt.Sprintf("label-%d", i), Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "labels"}, Assignments: []declaration.Assignment{
			{Column: "node-id", Value: declaration.Int64(row.id)}, {Column: "label", Value: declaration.String(row.label)},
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
