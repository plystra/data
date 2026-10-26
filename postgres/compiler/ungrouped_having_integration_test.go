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

func TestGeneratedUngroupedHavingPostgres(t *testing.T) {
	if os.Getenv("PLYSTRA_RUN_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set PLYSTRA_RUN_POSTGRES_INTEGRATION=1 for disposable PostgreSQL tests")
	}
	directory, analysis, response := analyzeUngroupedHaving(t, "", "")
	writeAggregateArtifacts(t, directory, emitAggregateAccess(t, ungroupedHavingEmitRequest(t, analysis, response)))
	writeAggregateFile(t, directory, "checks/provider_integration_test.go", []byte(ungroupedHavingConsumer))
	members := aggregateSchemaMembers(response.Output.Roots)
	seed, err := json.Marshal(ungroupedHavingSeed(t, members))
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
			args = append(args, "./checks", "-run", "^TestGeneratedUngroupedHaving$", "-count=1", "-timeout=60s")
			runAccessFixture(t, directory, args...)
		})
	}
}

func ungroupedHavingSeed(t *testing.T, members []compiler.SchemaMember) database.Plan {
	t.Helper()
	seeds := make([]compiler.SchemaMember, len(members))
	for i, member := range members {
		member.Model.Queries = nil
		member.Model.Plans = nil
		add := func(table string, assignments ...declaration.Assignment) {
			member.Model.Queries = append(member.Model.Queries, declaration.Query{
				ID: fmt.Sprintf("seed-%d", len(member.Model.Queries)), Operation: declaration.OperationInsert,
				Table: declaration.Ref{Symbol: table}, Assignments: assignments,
			})
		}
		if member.MemberID == "checks.member/v1" {
			for _, id := range []int64{1, 2, 3} {
				add("scopes", declaration.Assignment{Column: "id", Value: declaration.Int64(id)})
			}
		} else {
			for i, scope := range []int64{2, 3, 3, 3, 4} {
				assignments := []declaration.Assignment{{Column: "id", Value: declaration.Int64(int64(i + 1))}, {Column: "scope", Value: declaration.Int64(scope)}}
				if i == 1 || i == 2 || i == 4 {
					score, amount := int64(0), 0.0
					if i == 2 {
						score, amount = 10, 2.5
					} else if i == 4 {
						score, amount = -5, -7.5
					}
					assignments = append(assignments, declaration.Assignment{Column: "score", Value: declaration.Int64(score)}, declaration.Assignment{Column: "amount", Value: declaration.Float64(amount)})
				}
				add("records", assignments...)
			}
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

const ungroupedHavingConsumer = `//go:build integration
package checks_test
import (
 "context"
 _ "embed"
 "encoding/json"
 "errors"
 "reflect"
 "testing"
 "time"
 "example.com/havingfixture/contract"
 access "example.com/havingfixture/dataaccess/database.primary/providers/checks.member/v1"
 "github.com/plystra/data/database"
 "github.com/plystra/data/postgres"
 "github.com/plystra/kernel/configuration"
)
//go:embed seed.json
var seed []byte
func TestGeneratedUngroupedHaving(t *testing.T) {
 ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
 defer cancel()
 resolver, err := configuration.NewResolver(configuration.ResolverOptions{MaximumValueBytes: 4096})
 if err != nil { t.Fatal(err) }
 reference, err := configuration.NewEnvironmentReference("PLYSTRA_CHECK_DATABASE_URL")
 if err != nil { t.Fatal(err) }
 secret, err := resolver.Resolve(ctx, reference)
 if err != nil { t.Fatal("resolve test database secret failed") }
 backend, err := postgres.New(postgres.Config{URL: secret, MaxConnections: 2, HealthTimeout: 5*time.Second})
 if err != nil { t.Fatal(err) }
 if err := backend.Start(ctx); err != nil { t.Fatal(err) }
 defer backend.Stop(context.Background())
 provider, err := access.New(backend)
 if err != nil { t.Fatal(err) }
 var resource contract.Resource = provider
 // COUNT returns a present zero on empty input; grouped input has no group here.
 empty, err := resource.Required(ctx, contract.Request{Scope: 1})
 if err != nil || !reflect.DeepEqual(empty, contract.Summary{}) { t.Fatalf("empty aggregate: %#v, %v", empty, err) }
 var plan database.Plan
 if err := json.Unmarshal(seed, &plan); err != nil { t.Fatal(err) }
 if _, err := backend.Exec(ctx, plan); err != nil { t.Fatal("compiled seed failed", err) }
 zero, ten, amount := int64(0), int64(10), 2.5
 cases := []struct { name string; request contract.Request; want contract.Summary }{
  {"empty", contract.Request{Scope: 1}, contract.Summary{}},
  {"all NULL", contract.Request{Scope: 2, Expected: 1, Threshold: 100}, contract.Summary{Rows: 1}},
  {"zero and NULL", contract.Request{Scope: 3, Expected: 3}, contract.Summary{Rows: 3, Present: 2, Minimum: &zero, Maximum: &ten, Amount: &amount}},
 }
 for _, test := range cases { t.Run(test.name, func(t *testing.T) {
  row, err := resource.Required(ctx, test.request)
  if err != nil || !reflect.DeepEqual(row, test.want) { t.Fatalf("required: %#v, %v; want %#v", row, err, test.want) }
  optional, err := resource.Optional(ctx, test.request)
  if err != nil || optional == nil || !reflect.DeepEqual(*optional, test.want) { t.Fatalf("optional: %#v, %v", optional, err) }
  rows, err := resource.Many(ctx, test.request)
  if err != nil || len(rows) != 1 || !reflect.DeepEqual(rows[0], test.want) { t.Fatalf("many: %#v, %v", rows, err) }
  joined, err := resource.Joined(ctx, test.request)
  if err != nil || joined == nil || !reflect.DeepEqual(*joined, test.want) { t.Fatalf("joined: %#v, %v", joined, err) }
 }) }
 // Count and threshold mismatches filter the sole aggregate row.
 for _, request := range []contract.Request{{Scope: 1, Expected: 1}, {Scope: 3, Expected: 2}, {Scope: 3, Expected: 3, Threshold: 1}} {
  row, err := resource.Required(ctx, request)
  if !errors.Is(err, database.ErrNotFound) || !reflect.DeepEqual(row, contract.Summary{}) { t.Fatalf("failed required: %#v, %v", row, err) }
  optional, err := resource.Optional(ctx, request)
  if err != nil || optional != nil { t.Fatalf("failed optional: %#v, %v", optional, err) }
  rows, err := resource.Many(ctx, request)
  if err != nil || len(rows) != 0 { t.Fatalf("failed many: %#v, %v", rows, err) }
  joined, err := resource.Joined(ctx, request)
  if err != nil || joined != nil { t.Fatalf("failed joined: %#v, %v", joined, err) }
 }
 for i, test := range []struct { scope, wrong, expected int64 }{{1, 1, 0}, {3, 2, 3}} {
  id := int64(100+i)
  result, err := resource.Write(ctx, contract.WriteRequest{ID: id, Scope: test.scope, Expected: test.wrong})
  if !errors.Is(err, database.ErrNotFound) || result != (contract.Written{}) { t.Fatalf("failed plan leaked output: %#v, %v", result, err) }
  persisted, err := resource.Get(ctx, contract.Key{ID: id})
  if err != nil || persisted != nil { t.Fatalf("failed guard retained earlier insert: %#v, %v", persisted, err) }
  want := contract.Written{ID: id, Observed: test.expected}
  result, err = resource.Write(ctx, contract.WriteRequest{ID: id, Scope: test.scope, Expected: test.expected})
  if err != nil || result != want { t.Fatalf("valid plan cannot reuse rolled-back key: %#v, %v", result, err) }
  persisted, err = resource.Get(ctx, contract.Key{ID: id})
  if err != nil || persisted == nil || *persisted != want { t.Fatalf("aggregate result binding was not persisted: %#v, %v", persisted, err) }
 }
}
`
