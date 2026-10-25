package compiler_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	postgres "github.com/plystra/data/postgres/compiler"
)

const uuidLiteralText = "01234567-89AB-CDEF-0123-456789ABCDEF"
const uuidLiteralSQL = "'01234567-89ab-cdef-0123-456789abcdef'::uuid"

func uuidLiteralSchemaMember() postgres.SchemaMember {
	return literalSchemaMember(declaration.TypeUUID, declaration.UUID(uuidLiteralText), declaration.UUID("ffffffff-ffff-ffff-ffff-ffffffffffff"), declaration.UUID("00000000-0000-0000-0000-000000000000"))
}

func literalSchemaMember(kind declaration.ScalarType, value, updated, invalid declaration.Value) postgres.SchemaMember {
	table := declaration.Table{ID: "records", Columns: []declaration.Column{
		{ID: "id", Type: declaration.TypeInt64},
		{ID: "identity", Type: kind, Default: value},
		{ID: "optional", Type: kind, Nullable: true},
	}, Constraints: []declaration.Constraint{
		{ID: "records-pk", Kind: declaration.ConstraintPrimaryKey, Columns: []string{"id"}},
		{ID: "allowed", Kind: declaration.ConstraintCheck, Check: declaration.Predicate{Kind: declaration.PredicateNotEqual, Left: declaration.ColumnRef{Column: "identity"}, Value: invalid}},
	}}
	projection := []declaration.Projection{{Column: "identity"}, {Column: "optional"}}
	results := []declaration.ResultField{{ID: "identity", Source: "identity", Type: kind}, {ID: "optional", Source: "optional", Type: kind, Nullable: true}}
	return postgres.SchemaMember{MemberID: "identities.records/v1", Resource: "database.primary", Model: declaration.Model{
		Namespace: "identities", Tables: []declaration.Table{table},
		Migrations: []declaration.Migration{{ID: "initial", Version: 1,
			Snapshot:   []declaration.MigrationSchema{{Namespace: "identities", Tables: []declaration.Table{table}}},
			Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "records"}}},
		}},
		Queries: []declaration.Query{
			{ID: "default", Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "records"}, Assignments: []declaration.Assignment{{Column: "id", Value: declaration.Int64(1)}}, Returning: projection, Results: results},
			{ID: "insert", Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "records"}, Assignments: []declaration.Assignment{{Column: "id", Value: declaration.Int64(2)}, {Column: "identity", Value: value}}, Returning: projection, Results: results},
			{ID: "read", Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: "records"}, Projection: projection, Results: results, Predicate: declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "identity"}, Value: value}, Ordering: []declaration.Ordering{{Column: "id", Direction: declaration.OrderingAscending}}},
			{ID: "update", Operation: declaration.OperationUpdate, Table: declaration.Ref{Symbol: "records"}, Assignments: []declaration.Assignment{{Column: "identity", Value: updated}}, Predicate: declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Int64(2)}, Returning: projection, Results: results},
			{ID: "invalid", Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "records"}, Assignments: []declaration.Assignment{{Column: "id", Value: declaration.Int64(3)}, {Column: "identity", Value: invalid}}},
		},
		Plans: []declaration.Plan{
			{ID: "create", Statements: []declaration.PlanStatement{
				{ID: "default", Query: declaration.Ref{Symbol: "default"}, Cardinality: declaration.CardinalityExactlyOne, Affected: declaration.AffectedRows{Set: true, Min: 1, Max: 1}},
				{ID: "insert", Query: declaration.Ref{Symbol: "insert"}, Cardinality: declaration.CardinalityExactlyOne, Affected: declaration.AffectedRows{Set: true, Min: 1, Max: 1}},
				{ID: "read", Query: declaration.Ref{Symbol: "read"}, Cardinality: declaration.CardinalityMany},
			}},
			{ID: "reject", Statements: []declaration.PlanStatement{
				{ID: "update", Query: declaration.Ref{Symbol: "update"}, Cardinality: declaration.CardinalityExactlyOne, Affected: declaration.AffectedRows{Set: true, Min: 1, Max: 1}},
				{ID: "invalid", Query: declaration.Ref{Symbol: "invalid"}, Cardinality: declaration.CardinalityNone, Affected: declaration.AffectedRows{Set: true, Min: 1, Max: 1}},
			}},
		},
	}}
}

func TestCompileUUIDLiterals(t *testing.T) {
	member := uuidLiteralSchemaMember()
	schema, err := postgres.CompileSchema([]postgres.SchemaMember{member})
	if err != nil || !strings.Contains(schema.SQL, "UUID NOT NULL DEFAULT "+uuidLiteralSQL) || !strings.Contains(schema.SQL, `CHECK ("identity" <> '00000000-0000-0000-0000-000000000000'::uuid)`) {
		t.Fatalf("UUID schema: %s, %v", schema.SQL, err)
	}
	again, err := postgres.CompileSchema([]postgres.SchemaMember{member})
	if err != nil || !reflect.DeepEqual(schema, again) {
		t.Fatal("UUID schema is not deterministic", err)
	}
	migrations, err := postgres.CompileMigrations([]postgres.SchemaMember{member}, "compiler/uuid", postgres.MigrationHistory{})
	if err != nil || len(migrations) != 1 || !strings.Contains(migrations[0].SQL, uuidLiteralSQL) {
		t.Fatal("migration omitted UUID default", err)
	}
	queries, err := postgres.CompileQueries([]postgres.SchemaMember{member})
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range queries {
		if strings.HasSuffix(query.Path, "/insert.sql") && !strings.Contains(query.SQL, uuidLiteralSQL) {
			t.Fatal("INSERT omitted UUID literal", query.SQL)
		}
		if strings.HasSuffix(query.Path, "/read.sql") && !strings.Contains(query.SQL, `WHERE "identity" = `+uuidLiteralSQL) {
			t.Fatal("predicate omitted UUID literal", query.SQL)
		}
	}
	plans, err := postgres.CompilePlans([]postgres.SchemaMember{member})
	if err != nil || len(plans) != 2 || len(plans[0].Plan.Statements[1].Args) != 0 || !strings.Contains(plans[0].Plan.Statements[1].SQL, uuidLiteralSQL) {
		t.Fatal("atomic plan omitted closed UUID literal", err)
	}
	member.Model.Migrations = append(member.Model.Migrations, declaration.Migration{ID: "extra", Version: 2, Predecessors: []declaration.Ref{{Symbol: "initial"}}, Snapshot: member.Model.Migrations[0].Snapshot, Operations: []declaration.MigrationOperation{
		{Kind: declaration.MigrationAddColumn, Table: declaration.Ref{Symbol: "records"}, Column: declaration.Column{ID: "extra", Type: declaration.TypeUUID, Default: declaration.UUID(uuidLiteralText)}},
	}})
	added, err := postgres.CompileMigrations([]postgres.SchemaMember{member}, "compiler/uuid", postgres.MigrationHistory{})
	if err != nil || len(added) != 2 || !strings.Contains(added[1].SQL, `ADD COLUMN "extra" UUID NOT NULL DEFAULT `+uuidLiteralSQL) || !reflect.DeepEqual(migrations[0], added[0]) {
		t.Fatal("ADD COLUMN UUID default or frozen initial migration changed", err)
	}
}
