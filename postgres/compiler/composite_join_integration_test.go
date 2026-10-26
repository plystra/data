//go:build integration

package compiler_test

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/plystra/data/database"
	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestGeneratedCompositeJoinPostgres(t *testing.T) {
	if os.Getenv("PLYSTRA_RUN_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set PLYSTRA_RUN_POSTGRES_INTEGRATION=1 for disposable PostgreSQL tests")
	}
	directory, analysis, response := analyzeCompositeJoin(t, "", "")
	writeAggregateArtifacts(t, directory, emitAggregateAccess(t, compositeJoinEmitRequest(t, analysis, response)))
	consumer, err := os.ReadFile("testdata/composite-join/provider_integration_test.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	writeAggregateFile(t, directory, "checks/provider_integration_test.go", consumer)
	members := aggregateSchemaMembers(response.Output.Roots)
	seed, err := json.Marshal(compositeJoinSeed(t, members))
	if err != nil {
		t.Fatal(err)
	}
	writeAggregateFile(t, directory, "checks/seed.json", seed)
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
			args = append(args, "./checks", "-run", "^TestGeneratedCompositeJoin$", "-count=1", "-timeout=60s")
			runAccessFixture(t, directory, args...)
		})
	}
}

func compositeJoinSeed(t *testing.T, members []compiler.SchemaMember) database.Plan {
	t.Helper()
	seeds := make([]compiler.SchemaMember, len(members))
	for i, member := range members {
		member.Model.Queries = nil
		member.Model.Plans = nil
		type seedRow struct {
			tenant   string
			id, zone int64
			nullZone bool
			label    string
		}
		rows := []seedRow{
			{"a", 1, 7, false, "A one"}, {"a", 2, 7, false, ""}, {"a", 3, 0, true, ""},
			{"a", 4, 7, false, ""}, {"a", 5, 7, false, ""},
			{"b", 1, 7, false, "B one"}, {"b", 2, 7, false, "B two"},
		}
		table := "records"
		if member.MemberID == "labels.member/v1" {
			table = "labels"
			rows = []seedRow{
				{"a", 1, 7, false, "A one"}, {"a", 5, 7, false, ""},
				{"b", 1, 7, false, "B one"}, {"b", 2, 7, false, "B two"},
				{"c", 1, 7, false, "C one"}, {"a", 3, 0, true, "NULL zone"}, {"a", 4, 8, false, "wrong zone"},
			}
		}
		for j, row := range rows {
			assignments := []declaration.Assignment{{Column: "id", Value: declaration.Int64(row.id)}, {Column: "tenant", Value: declaration.String(row.tenant)}}
			if !row.nullZone {
				assignments = append(assignments, declaration.Assignment{Column: "zone", Value: declaration.Int64(row.zone)})
			}
			if table == "labels" {
				assignments = append(assignments, declaration.Assignment{Column: "label", Value: declaration.String(row.label)})
			}
			member.Model.Queries = append(member.Model.Queries, declaration.Query{ID: fmt.Sprintf("seed-%d", j), Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: table}, Assignments: assignments})
		}
		seeds[i] = member
	}
	queries, err := compiler.CompileQueries(seeds)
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
