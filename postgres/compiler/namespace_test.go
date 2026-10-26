package compiler_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestCompileRejectsPostgresReservedNamespaces(t *testing.T) {
	for _, namespace := range []string{"pg_", "pg_records", "pg_catalog", "pg_temp", "pg_toast"} {
		t.Run(namespace, func(t *testing.T) {
			member := identifierMember()
			member.Model.Namespace = namespace
			if artifact, err := compiler.CompileSchema([]compiler.SchemaMember{member}); !errors.Is(err, compiler.ErrSchemaCompilation) || artifact != (compiler.SchemaArtifact{}) || !strings.Contains(err.Error(), namespace) {
				t.Fatalf("reserved namespace schema emitted: %#v, %v", artifact, err)
			}
			if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); !errors.Is(err, compiler.ErrQueryCompilation) || artifacts != nil {
				t.Fatalf("reserved current namespace accepted: %#v, %v", artifacts, err)
			}
			member.Model.Namespace = "names"
			member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
				Snapshot:   []declaration.MigrationSchema{{Namespace: namespace, Tables: member.Model.Tables}},
				Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "records"}}},
			}}
			if artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/names", compiler.MigrationHistory{}); !errors.Is(err, compiler.ErrSchemaCompilation) || artifacts != nil || !strings.Contains(err.Error(), namespace) {
				t.Fatalf("reserved frozen namespace emitted: %#v, %v", artifacts, err)
			}
			imported := identifierMember()
			imported.MemberID, imported.Model.Namespace = "other.records/v1", "other"
			member.Model.Imports = []string{imported.MemberID}
			member.Model.Migrations[0].Snapshot[0].Namespace = "names"
			member.Model.Migrations[0].Snapshot = append(member.Model.Migrations[0].Snapshot,
				declaration.MigrationSchema{Member: imported.MemberID, Namespace: namespace, Tables: imported.Model.Tables})
			member.Model.Migrations[0].Operations[0].Table.Member = imported.MemberID
			if artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member, imported}, "compiler/names", compiler.MigrationHistory{}); !errors.Is(err, compiler.ErrSchemaCompilation) || artifacts != nil || !strings.Contains(err.Error(), namespace) {
				t.Fatalf("reserved imported frozen namespace emitted: %#v, %v", artifacts, err)
			}
		})
	}
}

func TestCompilePostgresNamespaceChecksOnlyReservedPrefix(t *testing.T) {
	for _, namespace := range []string{"pg", "pgrecords", "app_pg", "pgx_records", "public"} {
		member := namespaceMember(namespace)
		if _, err := compiler.CompileSchema([]compiler.SchemaMember{member}); err != nil {
			t.Fatal("ordinary namespace rejected", namespace, err)
		}
		if _, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err != nil {
			t.Fatal("ordinary namespace query rejected", namespace, err)
		}
		if _, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/names", compiler.MigrationHistory{}); err != nil {
			t.Fatal("ordinary namespace migration rejected", namespace, err)
		}
	}
	member := systemColumnMigrationMember("added", true)
	imported := identifierMember()
	imported.MemberID, imported.Model.Namespace = "other.records/v1", "other"
	member.Model.Imports = []string{imported.MemberID}
	member.Model.Migrations[0].Snapshot = append(member.Model.Migrations[0].Snapshot,
		declaration.MigrationSchema{Member: imported.MemberID, Namespace: "pg_unused", Tables: imported.Model.Tables})
	artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member, imported}, "compiler/names", compiler.MigrationHistory{})
	if err != nil || len(artifacts) != 1 || strings.Contains(artifacts[0].SQL, "pg_unused") {
		t.Fatal("unused frozen namespace affected migration", err)
	}
}

func namespaceMember(namespace string) compiler.SchemaMember {
	member := identifierMember()
	member.Model.Namespace = namespace
	member.Model.Tables[0].Constraints = []declaration.Constraint{{ID: "pg-key", Kind: declaration.ConstraintPrimaryKey, Columns: []string{"id"}}}
	member.Model.Tables[0].Indexes = []declaration.Index{{ID: "pg-index", Columns: []string{"id"}}}
	member.Model.Queries = []declaration.Query{{ID: "read", Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: "records"},
		Projection: []declaration.Projection{{Column: "id", Alias: "pg-value"}}, Results: []declaration.ResultField{{ID: "value", Source: "pg-value", Type: declaration.TypeInt64}},
	}}
	member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
		Snapshot:   []declaration.MigrationSchema{{Namespace: namespace, Tables: member.Model.Tables}},
		Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "records"}}},
	}}
	return member
}
