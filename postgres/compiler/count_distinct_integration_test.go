//go:build integration

package compiler_test

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/plystra/data/database"
	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestCountDistinctScalarsPostgres(t *testing.T) {
	ctx, backend := checkDatabase(t)
	member := compiler.SchemaMember{MemberID: "scalars.counts/v1", Resource: "database.primary", Model: declaration.Model{Namespace: "scalars"}}
	table := declaration.Table{ID: "records"}
	query := declaration.Query{ID: "counts", Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: table.ID}}
	zero, other := []declaration.Assignment{}, []declaration.Assignment{}
	for _, column := range []struct {
		kind        declaration.ScalarType
		zero, other declaration.Value
	}{
		{declaration.TypeBool, declaration.Bool(false), declaration.Bool(true)},
		{declaration.TypeBytes, declaration.Bytes(""), declaration.Bytes("00ff")},
		{declaration.TypeFloat64, declaration.Float64(0), declaration.Float64(-1.25)},
		{declaration.TypeInt64, declaration.Int64(0), declaration.Int64(-17)},
		{declaration.TypeUint64, declaration.Uint64(0), declaration.Uint64(^uint64(0))},
		{declaration.TypeString, declaration.String(""), declaration.String("'_%\\")},
		{declaration.TypeUUID, declaration.UUID("00000000-0000-0000-0000-000000000000"), declaration.UUID("01234567-89ab-cdef-0123-456789abcdef")},
		{declaration.TypeTimestamp, declaration.Timestamp(time.Time{}.Format(time.RFC3339Nano)), declaration.Timestamp("2026-10-26T09:08:07.123456789+09:00")},
	} {
		name := string(column.kind)
		table.Columns = append(table.Columns, declaration.Column{ID: name, Type: column.kind, Nullable: true})
		query.Projection = append(query.Projection, declaration.Projection{Aggregate: declaration.AggregateCount, Distinct: true, Column: name, Alias: name})
		query.Results = append(query.Results, declaration.ResultField{ID: name, Source: name, Type: declaration.TypeInt64})
		zero = append(zero, declaration.Assignment{Column: name, Value: column.zero})
		other = append(other, declaration.Assignment{Column: name, Value: column.other})
	}
	member.Model.Tables, member.Model.Queries = []declaration.Table{table}, []declaration.Query{query}
	member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1, Snapshot: []declaration.MigrationSchema{{Namespace: member.Model.Namespace, Tables: member.Model.Tables}},
		Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: query.Table}},
	}}
	artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/count-distinct", compiler.MigrationHistory{})
	if err != nil {
		t.Fatal(err)
	}
	applyChecks(t, ctx, backend, artifacts)
	compiled, err := compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil {
		t.Fatal(err)
	}
	statement := database.Statement{ID: "counts", SQL: compiled[0].SQL, ReturnsRows: true, Cardinality: database.CardinalityExactlyOne}
	for range query.Results {
		statement.ResultColumns = append(statement.ResultColumns, database.ResultColumn{Kind: database.ValueInt64})
	}
	check := func(want int64) {
		t.Helper()
		result, err := backend.Exec(ctx, database.Plan{Statements: []database.Statement{statement}})
		if err != nil || len(result.Statements) != 1 || len(result.Statements[0].Rows) != 1 || len(result.Statements[0].Rows[0]) != 8 {
			t.Fatal("scalar count failed", err)
		}
		for i, value := range result.Statements[0].Rows[0] {
			if value.Kind != database.ValueInt64 || value.Int64 != want {
				t.Fatalf("scalar %s: %#v, want %d", query.Results[i].ID, value, want)
			}
		}
	}
	check(0)
	member.Model.Queries = nil
	for i, assignments := range [][]declaration.Assignment{zero, zero, other, nil} {
		member.Model.Queries = append(member.Model.Queries, declaration.Query{ID: fmt.Sprintf("insert-%d", i), Operation: declaration.OperationInsert, Table: query.Table, Assignments: assignments})
	}
	compiled, err = compiler.CompileQueries([]compiler.SchemaMember{member})
	if err != nil {
		t.Fatal(err)
	}
	seed := database.Plan{}
	for i, query := range compiled {
		seed.Statements = append(seed.Statements, database.Statement{ID: fmt.Sprintf("seed-%d", i), SQL: query.SQL, Affected: database.ExactAffectedRows(1)})
	}
	if _, err := backend.Exec(ctx, seed); err != nil {
		t.Fatal("compiled scalar seed failed", err)
	}
	check(2)
}

func TestGeneratedCountDistinctPostgres(t *testing.T) {
	if os.Getenv("PLYSTRA_RUN_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set PLYSTRA_RUN_POSTGRES_INTEGRATION=1 for disposable PostgreSQL tests")
	}
	directory, analysis, response := analyzeCountDistinct(t, "", "")
	writeAggregateArtifacts(t, directory, emitAggregateAccess(t, countDistinctEmitRequest(t, analysis, response)))
	consumer, err := os.ReadFile("testdata/count-distinct/provider_integration_test.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	writeAggregateFile(t, directory, "checks/provider_integration_test.go", consumer)
	members := aggregateSchemaMembers(response.Output.Roots)
	seed, err := json.Marshal(countDistinctSeed(t, members))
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
	artifacts, err := compiler.CompileMigrations(members, "compiler/count-distinct", compiler.MigrationHistory{})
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
			args = append(args, "./checks", "-run", "^TestGeneratedCountDistinct$", "-count=1", "-timeout=60s")
			runAccessFixture(t, directory, args...)
		})
	}
}

func countDistinctSeed(t *testing.T, members []compiler.SchemaMember) database.Plan {
	t.Helper()
	seeds := make([]compiler.SchemaMember, len(members))
	for i, member := range members {
		member.Model.Queries, member.Model.Plans = nil, nil
		add := func(table string, assignments ...declaration.Assignment) {
			member.Model.Queries = append(member.Model.Queries, declaration.Query{
				ID: fmt.Sprintf("seed-%d", len(member.Model.Queries)), Operation: declaration.OperationInsert,
				Table: declaration.Ref{Symbol: table}, Assignments: assignments,
			})
		}
		if member.MemberID == "checks.member/v1" {
			for _, id := range []int64{1, 2, 3, 4} {
				add("scopes", declaration.Assignment{Column: "id", Value: declaration.Int64(id)})
			}
		} else {
			for _, row := range []struct {
				id, scope int64
				label     string
				null      bool
			}{
				{0, 2, "", true}, {0, 2, "", true},
				{1, 3, "", false}, {1, 3, "", false}, {2, 3, "", false}, {3, 3, "x", false},
				{42, 4, "\u00e9", false}, {42, 4, "e\u0301", false}, {43, 4, "\u00e9", false},
				{1, 100, "other scope", false},
			} {
				assignments := []declaration.Assignment{{Column: "id", Value: declaration.Int64(row.id)}, {Column: "scope", Value: declaration.Int64(row.scope)}}
				if !row.null {
					assignments = append(assignments, declaration.Assignment{Column: "label", Value: declaration.String(row.label)})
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
