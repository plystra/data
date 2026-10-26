package compiler_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/migration"
	"github.com/plystra/data/postgres/compiler"
)

func primaryKeyMember() compiler.SchemaMember {
	return compiler.SchemaMember{MemberID: "keys.records/v1", Resource: "database.primary", Model: declaration.Model{
		Namespace: "keys", Tables: []declaration.Table{{ID: "records",
			Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}, {ID: "other", Type: declaration.TypeInt64}},
			Constraints: []declaration.Constraint{
				{ID: "records-key", Kind: declaration.ConstraintPrimaryKey, Columns: []string{"id"}},
				{ID: "other-key", Kind: declaration.ConstraintPrimaryKey, Columns: []string{"other"}},
			},
		}},
	}}
}

func TestCompileRejectsMultiplePrimaryKeys(t *testing.T) {
	for _, frozen := range []bool{false, true} {
		name := "current table"
		if frozen {
			name = "frozen migration table"
		}
		t.Run(name, func(t *testing.T) {
			member := primaryKeyMember()
			if frozen {
				member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
					Snapshot:   []declaration.MigrationSchema{{Namespace: "keys", Tables: member.Model.Tables}},
					Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "records"}}},
				}}
				member.Model.Tables = nil
			}
			schema, err := compiler.CompileSchema([]compiler.SchemaMember{member})
			if !errors.Is(err, compiler.ErrSchemaCompilation) || schema != (compiler.SchemaArtifact{}) || !strings.Contains(err.Error(), "primary key") {
				t.Fatalf("invalid primary keys emitted schema: %#v, %v", schema, err)
			}
			migrations, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/keys", compiler.MigrationHistory{})
			if err == nil || len(migrations) != 0 || !strings.Contains(err.Error(), "primary key") {
				t.Fatalf("invalid primary keys emitted migrations: %#v, %v", migrations, err)
			}
		})
	}
}

func TestCompilePrimaryKeyScopesAndCompositeOrder(t *testing.T) {
	member := primaryKeyMember()
	member.Model.Tables[0].Constraints[0].Columns = []string{"other", "id"}
	member.Model.Tables[0].Constraints[1].Kind = declaration.ConstraintUnique
	member.Model.Tables = append(member.Model.Tables, declaration.Table{ID: "keyless", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}}},
		declaration.Table{ID: "another", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}}, Constraints: []declaration.Constraint{{ID: "another-key", Kind: declaration.ConstraintPrimaryKey, Columns: []string{"id"}}}})
	before, err := declaration.DigestModel(member.Model)
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := compiler.CompileSchema([]compiler.SchemaMember{member})
	if err != nil || !strings.Contains(artifact.SQL, `PRIMARY KEY ("other", "id")`) || !strings.Contains(artifact.SQL, `UNIQUE ("other")`) {
		t.Fatalf("valid key declarations rejected or reordered: %s, %v", artifact.SQL, err)
	}
	after, err := declaration.DigestModel(member.Model)
	if err != nil || before != after || !reflect.DeepEqual(member.Model.Tables[0].Constraints[0].Columns, []string{"other", "id"}) {
		t.Fatal("compilation mutated authored keys", err)
	}
}

func TestCompileRejectsRepeatedKeyColumns(t *testing.T) {
	for _, kind := range []declaration.ConstraintKind{declaration.ConstraintPrimaryKey, declaration.ConstraintUnique} {
		for _, frozen := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/snapshot=%t", kind, frozen), func(t *testing.T) {
				member := primaryKeyMember()
				member.Model.Tables[0].Constraints = []declaration.Constraint{{ID: "records-key", Kind: kind, Columns: []string{"id", "other", "id"}}}
				if frozen {
					member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
						Snapshot:   []declaration.MigrationSchema{{Namespace: "keys", Tables: member.Model.Tables}},
						Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "records"}}},
					}}
					member.Model.Tables = nil
				}
				schema, err := compiler.CompileSchema([]compiler.SchemaMember{member})
				if !errors.Is(err, compiler.ErrSchemaCompilation) || schema != (compiler.SchemaArtifact{}) || !strings.Contains(err.Error(), "repeats key column") {
					t.Fatalf("repeated key columns emitted schema: %#v, %v", schema, err)
				}
				migrations, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/keys", compiler.MigrationHistory{})
				if err == nil || len(migrations) != 0 || !strings.Contains(err.Error(), "repeats key column") {
					t.Fatalf("repeated key columns emitted migrations: %#v, %v", migrations, err)
				}
			})
		}
	}
}

func TestCompileRejectsNullablePrimaryKeys(t *testing.T) {
	for _, location := range []string{"current", "local snapshot", "imported snapshot"} {
		for _, nullable := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/nullable=%t", location, nullable), func(t *testing.T) {
				member := primaryKeyMember()
				member.Model.Tables[0].Constraints = member.Model.Tables[0].Constraints[:1]
				member.Model.Tables[0].Constraints[0].Columns = []string{"other", "id"}
				member.Model.Tables[0].Columns[0].Nullable = nullable
				if location == "current" {
					member.Model.Queries = []declaration.Query{{ID: "write", Operation: declaration.OperationInsert, Table: declaration.Ref{Symbol: "records"},
						Assignments: []declaration.Assignment{{Column: "id", Value: declaration.Int64(1)}, {Column: "other", Value: declaration.Int64(2)}},
					}}
					if nullable {
						member.Model.Queries[0].Assignments[0] = declaration.Assignment{Column: "id", SetNull: true}
					}
					member.Model.Plans = []declaration.Plan{{ID: "write-plan", Statements: []declaration.PlanStatement{{ID: "write", Query: declaration.Ref{Symbol: "write"}, Cardinality: declaration.CardinalityNone, Affected: declaration.AffectedRows{Set: true, Min: 1, Max: 1}}}}}
					schema, err := compiler.CompileSchema([]compiler.SchemaMember{member})
					if nullable {
						if !errors.Is(err, compiler.ErrSchemaCompilation) || schema != (compiler.SchemaArtifact{}) {
							t.Fatalf("nullable primary key emitted schema: %#v, %v", schema, err)
						}
					} else if err != nil || !strings.Contains(schema.SQL, `"id" BIGINT NOT NULL`) {
						t.Fatal("required primary key rejected", err)
					}
					queries, err := compiler.CompileQueries([]compiler.SchemaMember{member})
					if nullable && (err == nil || len(queries) != 0) || !nullable && (err != nil || len(queries) != 1) {
						t.Fatalf("primary-key query validation: %#v, %v", queries, err)
					}
					plans, err := compiler.CompilePlans([]compiler.SchemaMember{member})
					if nullable && (err == nil || len(plans) != 0) || !nullable && (err != nil || len(plans) != 1) {
						t.Fatalf("primary-key plan validation: %#v, %v", plans, err)
					}
					return
				}
				snapshot := declaration.MigrationSchema{Namespace: "keys", Tables: member.Model.Tables}
				if location == "imported snapshot" {
					member.Model.Imports = []string{"other.records/v1"}
					snapshot.Member = member.Model.Imports[0]
				}
				member.Model.Tables = nil
				member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1, Snapshot: []declaration.MigrationSchema{snapshot},
					Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Member: snapshot.Member, Symbol: "records"}}},
				}}
				members := []compiler.SchemaMember{member}
				if snapshot.Member != "" {
					members = append(members, compiler.SchemaMember{MemberID: snapshot.Member, Resource: member.Resource, Model: declaration.Model{Namespace: "current_other"}})
				}
				artifacts, err := compiler.CompileMigrations(members, "compiler/keys", compiler.MigrationHistory{})
				if nullable {
					if !errors.Is(err, compiler.ErrSchemaCompilation) || len(artifacts) != 0 || !strings.Contains(err.Error(), `primary key "records-key" column "id"`) {
						t.Fatalf("nullable primary key emitted new migration: %#v, %v", artifacts, err)
					}
				} else if err != nil || len(artifacts) != 1 || !strings.Contains(artifacts[0].SQL, `PRIMARY KEY ("other", "id")`) {
					t.Fatal("required composite migration rejected", err)
				}
			})
		}
	}
}

func TestCompileRetainsHistoricalNullablePrimaryKey(t *testing.T) {
	member, history := nullablePrimaryKeyHistory(t)
	if artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/new", compiler.MigrationHistory{}); !errors.Is(err, compiler.ErrSchemaCompilation) || len(artifacts) != 0 {
		t.Fatalf("fresh nullable primary key accepted: %v", err)
	}
	appendPrimaryKeyMigration(&member)
	artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/new", history)
	if err != nil || len(artifacts) != 2 || !reflect.DeepEqual(artifacts[0], history.Artifacts[0]) || artifacts[1].Definition.Compiler != "compiler/new" || !strings.Contains(artifacts[1].SQL, `ADD COLUMN "label" TEXT`) {
		t.Fatalf("historical key changed or later operation rejected: %#v, %v", artifacts, err)
	}
	if !member.Model.Migrations[0].Snapshot[0].Tables[0].Columns[0].Nullable {
		t.Fatal("compilation rewrote historical nullability")
	}
	member.Model.Migrations[0].Snapshot[0].Tables[0].Columns[0].Nullable = false
	if artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/new", history); !errors.Is(err, migration.ErrHistoryDrift) || len(artifacts) != 0 {
		t.Fatalf("changed historical nullability accepted: %#v, %v", artifacts, err)
	}
}

func nullablePrimaryKeyHistory(t *testing.T) (compiler.SchemaMember, compiler.MigrationHistory) {
	t.Helper()
	// Captured through the public compiler before nullable primary-key rejection.
	// PostgreSQL accepts this SQL and makes both key columns effectively required.
	data, err := os.ReadFile("testdata/primary-key-history.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		SourceCommit string
		Member       compiler.SchemaMember
		Artifacts    []compiler.Artifact
	}
	if err := json.Unmarshal(data, &fixture); err != nil || fixture.SourceCommit == "" || len(fixture.Artifacts) != 1 || fixture.Artifacts[0].Definition.Compiler != "data@"+fixture.SourceCommit {
		t.Fatal("invalid captured primary-key fixture", err)
	}
	return fixture.Member, compiler.MigrationHistory{Artifacts: fixture.Artifacts, Applied: []migration.HistoryEntry{artifactHistory(fixture.Artifacts[0])}}
}

func appendPrimaryKeyMigration(member *compiler.SchemaMember) {
	member.Model.Migrations = append(member.Model.Migrations, declaration.Migration{ID: "label", Version: 2,
		Predecessors: []declaration.Ref{{Symbol: "initial"}}, Snapshot: member.Model.Migrations[0].Snapshot,
		Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationAddColumn, Table: declaration.Ref{Symbol: "records"}, Column: declaration.Column{ID: "label", Type: declaration.TypeString, Nullable: true}}},
	})
}
