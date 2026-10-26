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

func TestGeneratedAggregateAccessPostgres(t *testing.T) {
	if os.Getenv("PLYSTRA_RUN_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set PLYSTRA_RUN_POSTGRES_INTEGRATION=1 for disposable PostgreSQL tests")
	}
	directory, analysis, response := analyzeAggregateAccess(t, "", "")
	emitted := emitAggregateAccess(t, aggregateEmitRequest(t, analysis, response))
	writeAggregateArtifacts(t, directory, emitted)
	consumer, err := os.ReadFile("testdata/aggregate-access/provider_integration_test.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	writeAggregateFile(t, directory, "checks/provider_integration_test.go", consumer)
	members := aggregateSchemaMembers(response.Output.Roots)
	seed, err := json.Marshal(aggregateSeedPlan(t, members))
	if err != nil {
		t.Fatal(err)
	}
	writeAggregateFile(t, directory, "checks/seed.json", seed)
	for _, race := range []bool{false, true} {
		name := "normal"
		if race {
			name = "race"
		}
		t.Run(name, func(t *testing.T) {
			ctx, backend := checkDatabase(t)
			for index := range members {
				members[index].Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
					Snapshot: []declaration.MigrationSchema{{Namespace: members[index].Model.Namespace, Tables: members[index].Model.Tables}},
					Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable,
						Table: declaration.Ref{Symbol: members[index].Model.Tables[0].ID}}},
				}}
			}
			artifacts, err := compiler.CompileMigrations(members, "compiler/check", compiler.MigrationHistory{})
			if err != nil {
				t.Fatal(err)
			}
			applyChecks(t, ctx, backend, artifacts)
			args := []string{"test", "-mod=mod", "-tags=integration"}
			if race {
				args = append(args, "-race")
			}
			args = append(args, "./checks", "-run", "^TestGeneratedAggregateAccess$", "-count=1", "-timeout=60s")
			runAccessFixture(t, directory, args...)
		})
	}
}

// Setup writes also use compiled declarations. Omitting nullable assignments
// creates SQL NULL without introducing a separate handwritten domain SQL path.
func aggregateSeedPlan(t *testing.T, members []compiler.SchemaMember) database.Plan {
	t.Helper()
	members = append([]compiler.SchemaMember(nil), members...)
	for index := range members {
		member := &members[index]
		member.Model.Queries = nil
		add := func(id string, assignments []declaration.Assignment) {
			member.Model.Queries = append(member.Model.Queries, declaration.Query{
				ID: id, Operation: declaration.OperationInsert,
				Table: declaration.Ref{Symbol: member.Model.Tables[0].ID}, Assignments: assignments,
			})
		}
		if member.MemberID == "metrics.member/v1" {
			for _, metric := range []struct {
				id     int64
				region string
				score  int64
				amount float64
				null   bool
			}{
				{1, "North", 10, 1.5, false}, {2, "North", 30, 2, false},
				{3, "East", 0, 0, true}, {4, "West", 0, 0, false}, {5, "West", 5, 10, false},
			} {
				assignments := []declaration.Assignment{
					{Column: "id", Value: declaration.Int64(metric.id)},
					{Column: "region", Value: declaration.String(metric.region)},
				}
				if !metric.null {
					assignments = append(assignments,
						declaration.Assignment{Column: "score", Value: declaration.Int64(metric.score)},
						declaration.Assignment{Column: "amount", Value: declaration.Float64(metric.amount)})
				}
				add(fmt.Sprintf("team-%d", metric.id), assignments)
			}
		} else {
			for index, record := range []struct {
				bucket string
				team   int64
			}{{"a", 1}, {"a", 1}, {"a", 2}, {"b", 404}, {"b", 3}, {"c", 3}, {"d", 4}, {"e", 5}} {
				add(fmt.Sprintf("record-%d", index), []declaration.Assignment{
					{Column: "bucket", Value: declaration.String(record.bucket)},
					{Column: "team-id", Value: declaration.Int64(record.team)},
				})
			}
		}
	}
	queries, err := compiler.CompileQueries(members)
	if err != nil {
		t.Fatal(err)
	}
	plan := database.Plan{}
	for index, query := range queries {
		plan.Statements = append(plan.Statements, database.Statement{
			ID: fmt.Sprintf("seed-%d", index), SQL: query.SQL, Affected: database.ExactAffectedRows(1),
		})
	}
	if err := plan.Validate(); err != nil {
		t.Fatal(err)
	}
	return plan
}

func aggregateSchemaMembers(roots []analyzer.Root) []compiler.SchemaMember {
	members := make([]compiler.SchemaMember, 0, len(roots))
	for _, root := range roots {
		members = append(members, compiler.SchemaMember{MemberID: root.MemberID, Resource: "database.primary", Model: root.Model})
	}
	return members
}
