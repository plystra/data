package compiler_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

var postgresSystemColumnNames = []string{"tableoid", "xmin", "cmin", "xmax", "cmax", "ctid"}

func TestCompileRejectsPostgresSystemColumnDefinitions(t *testing.T) {
	for _, name := range postgresSystemColumnNames {
		t.Run(name, func(t *testing.T) {
			member := identifierMember()
			member.Model.Tables[0].Columns[0].ID = name
			if artifact, err := compiler.CompileSchema([]compiler.SchemaMember{member}); !errors.Is(err, compiler.ErrSchemaCompilation) || artifact != (compiler.SchemaArtifact{}) || !strings.Contains(err.Error(), name) {
				t.Fatalf("system-column schema emitted: %#v, %v", artifact, err)
			}
			if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); !errors.Is(err, compiler.ErrQueryCompilation) || artifacts != nil {
				t.Fatalf("system-column query schema accepted: %#v, %v", artifacts, err)
			}
			for _, add := range []bool{false, true} {
				migrationMember := systemColumnMigrationMember(name, add)
				if artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{migrationMember}, "compiler/names", compiler.MigrationHistory{}); !errors.Is(err, compiler.ErrSchemaCompilation) || artifacts != nil || !strings.Contains(err.Error(), name) {
					t.Fatalf("system-column migration add=%t emitted: %#v, %v", add, artifacts, err)
				}
			}
		})
	}
}

func systemColumnMigrationMember(name string, add bool) compiler.SchemaMember {
	member := identifierMember()
	operation := declaration.MigrationOperation{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "records"}}
	if add {
		operation.Kind = declaration.MigrationAddColumn
		operation.Column = declaration.Column{ID: name, Type: declaration.TypeInt64, Nullable: true}
	} else {
		member.Model.Tables[0].Columns[0].ID = name
	}
	member.Model.Migrations = []declaration.Migration{{ID: "change", Version: 1,
		Snapshot:   []declaration.MigrationSchema{{Namespace: member.Model.Namespace, Tables: member.Model.Tables}},
		Operations: []declaration.MigrationOperation{operation},
	}}
	return member
}

func TestCompilePostgresSystemNamesOutsideColumnDefinitions(t *testing.T) {
	for _, name := range postgresSystemColumnNames {
		for _, scope := range []string{"table", "index", "key", "check", "output"} {
			t.Run(name+"/"+scope, func(t *testing.T) {
				member := systemNameScopeMember(name, scope)
				if _, err := compiler.CompileSchema([]compiler.SchemaMember{member}); err != nil {
					t.Fatal("valid system name rejected outside column definition", err)
				}
				if _, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err != nil {
					t.Fatal("valid output name rejected", err)
				}
				if _, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/names", compiler.MigrationHistory{}); err != nil {
					t.Fatal("valid migration name rejected", err)
				}
			})
		}
	}
}

func TestCompileSystemColumnChecksOnlyEmittedDefinitions(t *testing.T) {
	for _, name := range []string{"oid", "xmin-value", "tableoid-value"} {
		member := systemColumnMigrationMember(name, false)
		if _, err := compiler.CompileSchema([]compiler.SchemaMember{member}); err != nil {
			t.Fatal("ordinary column name rejected", name, err)
		}
		if _, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/names", compiler.MigrationHistory{}); err != nil {
			t.Fatal("ordinary migrated column rejected", name, err)
		}
	}
	for _, name := range postgresSystemColumnNames {
		member := systemColumnMigrationMember("added", true)
		member.Model.Migrations[0].Snapshot[0].Tables = append(member.Model.Migrations[0].Snapshot[0].Tables,
			declaration.Table{ID: "unused", Columns: []declaration.Column{{ID: name, Type: declaration.TypeInt64}}})
		artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/names", compiler.MigrationHistory{})
		if err != nil || len(artifacts) != 1 || strings.Contains(artifacts[0].SQL, name) {
			t.Fatal("unused snapshot system name affected emitted SQL", name, err)
		}
	}
}

func systemNameScopeMember(name, scope string) compiler.SchemaMember {
	member := identifierMember()
	table := &member.Model.Tables[0]
	switch scope {
	case "table":
		table.ID = name
	case "index":
		table.Indexes = []declaration.Index{{ID: name, Columns: []string{"id"}}}
	case "key":
		table.Constraints = []declaration.Constraint{{ID: name, Kind: declaration.ConstraintPrimaryKey, Columns: []string{"id"}}}
	case "check":
		table.Constraints = []declaration.Constraint{{ID: name, Kind: declaration.ConstraintCheck, Check: declaration.Predicate{Kind: declaration.PredicateIsNotNull, Left: declaration.ColumnRef{Column: "id"}}}}
	}
	member.Model.Queries = []declaration.Query{{ID: "read", Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: table.ID},
		Projection: []declaration.Projection{{Column: "id", Alias: name}},
		Results:    []declaration.ResultField{{ID: "value", Source: name, Type: declaration.TypeInt64}},
	}}
	member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
		Snapshot:   []declaration.MigrationSchema{{Namespace: member.Model.Namespace, Tables: member.Model.Tables}},
		Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: table.ID}}},
	}}
	return member
}
