package compiler_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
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
