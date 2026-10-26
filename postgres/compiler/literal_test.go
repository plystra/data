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

func TestCompileRejectsMixedStaticLiteralPayloads(t *testing.T) {
	for _, location := range []string{"current", "snapshot", "added column"} {
		for _, valid := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/valid=%t", location, valid), func(t *testing.T) {
				value := declaration.Int64(7)
				if !valid {
					value.String = "ignored"
				}
				table := declaration.Table{ID: "records", Columns: []declaration.Column{{ID: "value", Type: declaration.TypeInt64, Default: value}}}
				member := compiler.SchemaMember{MemberID: "literals.records/v1", Resource: "database.primary", Model: declaration.Model{Namespace: "literals", Tables: []declaration.Table{table}}}
				if location == "current" {
					artifact, err := compiler.CompileSchema([]compiler.SchemaMember{member})
					if valid {
						if err != nil || !strings.Contains(artifact.SQL, "DEFAULT 7") {
							t.Fatal("valid default rejected", err)
						}
					} else if !errors.Is(err, compiler.ErrSchemaCompilation) || artifact != (compiler.SchemaArtifact{}) || !strings.Contains(err.Error(), "ignored fields") {
						t.Fatalf("mixed default emitted schema: %#v, %v", artifact, err)
					}
					return
				}
				member.Model.Tables = nil
				operation := declaration.MigrationOperation{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "records"}}
				if location == "added column" {
					table.Columns[0].Default = declaration.Value{}
					operation.Kind = declaration.MigrationAddColumn
					operation.Column = declaration.Column{ID: "extra", Type: declaration.TypeInt64, Default: value}
				}
				member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
					Snapshot: []declaration.MigrationSchema{{Namespace: "literals", Tables: []declaration.Table{table}}}, Operations: []declaration.MigrationOperation{operation},
				}}
				artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/literals", compiler.MigrationHistory{})
				if valid {
					if err != nil || len(artifacts) != 1 || !strings.Contains(artifacts[0].SQL, "DEFAULT 7") {
						t.Fatal("valid migration default rejected", err)
					}
				} else if !errors.Is(err, compiler.ErrSchemaCompilation) || len(artifacts) != 0 || !strings.Contains(err.Error(), "ignored fields") {
					t.Fatalf("mixed default emitted migration: %#v, %v", artifacts, err)
				}
			})
		}
	}
}

func TestCompileValidatesDefaultScalarTypes(t *testing.T) {
	for _, value := range []declaration.Value{
		declaration.Bool(false), declaration.Bytes(""), declaration.Float64(0), declaration.Int64(0), declaration.Uint64(0),
		declaration.String(""), declaration.UUID("00000000-0000-0000-0000-000000000000"), declaration.Timestamp("0001-01-01T00:00:00Z"),
	} {
		for _, location := range []string{"current", "snapshot", "added column"} {
			for _, valid := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/valid=%t", value.Kind, location, valid), func(t *testing.T) {
					columnType := value.Kind
					if !valid {
						columnType = declaration.TypeString
						if value.Kind == columnType {
							columnType = declaration.TypeInt64
						}
					}
					table := declaration.Table{ID: "records", Columns: []declaration.Column{{ID: "value", Type: columnType, Default: value}}}
					member := compiler.SchemaMember{MemberID: "defaults.records/v1", Resource: "database.primary", Model: declaration.Model{Namespace: "defaults", Tables: []declaration.Table{table}}}
					if location == "current" {
						artifact, err := compiler.CompileSchema([]compiler.SchemaMember{member})
						if valid && (err != nil || artifact.SQL == "") || !valid && (!errors.Is(err, compiler.ErrSchemaCompilation) || artifact != (compiler.SchemaArtifact{})) {
							t.Fatalf("schema default type validation: %#v, %v", artifact, err)
						}
						return
					}
					operation := declaration.MigrationOperation{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "records"}}
					if location == "added column" {
						operation.Kind = declaration.MigrationAddColumn
						operation.Column = declaration.Column{ID: "extra", Type: columnType, Default: value}
						table.Columns[0].Default = declaration.Value{}
					}
					member.Model.Tables = nil
					member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1, Snapshot: []declaration.MigrationSchema{{Namespace: "defaults", Tables: []declaration.Table{table}}}, Operations: []declaration.MigrationOperation{operation}}}
					artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/defaults", compiler.MigrationHistory{})
					if valid && (err != nil || len(artifacts) != 1) || !valid && (!errors.Is(err, compiler.ErrSchemaCompilation) || len(artifacts) != 0) {
						t.Fatalf("migration default type validation: %#v, %v", artifacts, err)
					}
				})
			}
		}
	}
}

func TestCompileMigrationsRetainsHistoricalMixedLiteral(t *testing.T) {
	member, history := literalHistoryFixture(t)
	if artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/new", compiler.MigrationHistory{}); !errors.Is(err, compiler.ErrSchemaCompilation) || len(artifacts) != 0 {
		t.Fatalf("fresh mixed default accepted: %v", err)
	}
	appendLiteralMigration(&member)
	artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/new", history)
	if err != nil || len(artifacts) != 2 || !reflect.DeepEqual(artifacts[0], history.Artifacts[0]) || artifacts[1].Definition.Compiler != "compiler/new" || !strings.Contains(artifacts[1].SQL, "DEFAULT 'new'") {
		t.Fatalf("historical artifact changed or new migration rejected: %v", err)
	}
	if got := member.Model.Migrations[0].Snapshot[0].Tables[0].Columns[0].Default; got.Int64 != 7 || got.String != "ignored" {
		t.Fatal("historical logical declaration was rewritten")
	}
}

func literalHistoryFixture(t *testing.T) (compiler.SchemaMember, compiler.MigrationHistory) {
	t.Helper()
	// Captured with the public compiler at SourceCommit before closed literal
	// validation. Its logical declaration includes the previously ignored field.
	data, err := os.ReadFile("testdata/literal-history.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		SourceCommit string
		Member       compiler.SchemaMember
		Artifacts    []compiler.Artifact
	}
	if err := json.Unmarshal(data, &fixture); err != nil || fixture.SourceCommit == "" || len(fixture.Artifacts) != 1 || fixture.Artifacts[0].Definition.Compiler != "data@"+fixture.SourceCommit {
		t.Fatal("invalid captured historical fixture", err)
	}
	return fixture.Member, compiler.MigrationHistory{Artifacts: fixture.Artifacts, Applied: []migration.HistoryEntry{artifactHistory(fixture.Artifacts[0])}}
}

func appendLiteralMigration(member *compiler.SchemaMember) {
	member.Model.Migrations = append(member.Model.Migrations, declaration.Migration{ID: "label", Version: 2,
		Predecessors: []declaration.Ref{{Symbol: "initial"}}, Snapshot: member.Model.Migrations[0].Snapshot,
		Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationAddColumn, Table: declaration.Ref{Symbol: "records"}, Column: declaration.Column{ID: "label", Type: declaration.TypeString, Default: declaration.String("new")}}},
	})
}
