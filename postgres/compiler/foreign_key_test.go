package compiler_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func foreignKeyMembers(kind declaration.ConstraintKind, key, references []string, index, unique bool) []compiler.SchemaMember {
	columns := []declaration.Column{{ID: "a", Type: declaration.TypeInt64}, {ID: "b", Type: declaration.TypeInt64}, {ID: "c", Type: declaration.TypeInt64}}
	parent := declaration.Table{ID: "parents", Columns: columns}
	if index {
		parent.Indexes = []declaration.Index{{ID: "parent-key", Columns: key, Unique: unique}}
	} else if kind != "" {
		parent.Constraints = []declaration.Constraint{{ID: "parent-key", Kind: kind, Columns: key}}
	}
	child := declaration.Table{ID: "children", Columns: columns, Constraints: []declaration.Constraint{{
		ID: "parent-ref", Kind: declaration.ConstraintForeignKey, Columns: []string{"a", "b", "c"}[:len(references)],
		ReferencedTable: declaration.Ref{Member: "parents.data/v1", Symbol: "parents"}, ReferencedCols: references,
	}}}
	// The referencing namespace sorts first, so its FK must wait for another
	// member's index rather than relying on member or table traversal order.
	return []compiler.SchemaMember{
		{MemberID: "children.data/v1", Resource: "database.primary", Model: declaration.Model{Namespace: "children", Imports: []string{"parents.data/v1"}, Tables: []declaration.Table{child}}},
		{MemberID: "parents.data/v1", Resource: "database.primary", Model: declaration.Model{Namespace: "parents", Tables: []declaration.Table{parent}}},
	}
}

func TestCompileForeignKeyRequiresExactTargetKey(t *testing.T) {
	for _, test := range []struct {
		name      string
		kind      declaration.ConstraintKind
		key, refs []string
		index     bool
		unique    bool
		accepted  bool
	}{
		{"primary", declaration.ConstraintPrimaryKey, []string{"a", "b"}, []string{"a", "b"}, false, false, true},
		{"unique", declaration.ConstraintUnique, []string{"a", "b"}, []string{"a", "b"}, false, false, true},
		{"unique permutation", declaration.ConstraintUnique, []string{"a", "b"}, []string{"b", "a"}, false, false, true},
		{"unique index permutation", "", []string{"a", "b"}, []string{"b", "a"}, true, true, true},
		{"no key", "", nil, []string{"a", "b"}, false, false, false},
		{"ordinary index", "", []string{"a", "b"}, []string{"a", "b"}, true, false, false},
		{"key subset", declaration.ConstraintUnique, []string{"a"}, []string{"a", "b"}, false, false, false},
		{"key superset", declaration.ConstraintUnique, []string{"a", "b", "c"}, []string{"a", "b"}, false, false, false},
		{"different key", declaration.ConstraintPrimaryKey, []string{"b", "c"}, []string{"a", "b"}, false, false, false},
		{"repeated reference", declaration.ConstraintUnique, []string{"a", "b"}, []string{"a", "a"}, false, false, false},
		{"repeated key", declaration.ConstraintUnique, []string{"a", "a"}, []string{"a", "b"}, false, false, false},
		{"repeated index key", "", []string{"a", "a"}, []string{"a", "b"}, true, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			members := foreignKeyMembers(test.kind, test.key, test.refs, test.index, test.unique)
			before := append([]string(nil), test.refs...)
			artifact, err := compiler.CompileSchema(members)
			rejectedContext := "parent-ref"
			if test.name == "repeated key" {
				rejectedContext = `constraint "parent-key" repeats key column "a"`
			}
			if test.accepted {
				if err != nil || artifact.SQL == "" || artifact.Digest != compiler.DigestSQL(artifact.SQL) {
					t.Fatalf("valid target key rejected: %#v, %v", artifact, err)
				}
			} else if !errors.Is(err, compiler.ErrSchemaCompilation) || artifact != (compiler.SchemaArtifact{}) || !strings.Contains(err.Error(), rejectedContext) {
				t.Fatalf("invalid target key emitted an artifact: %#v, %v", artifact, err)
			}
			if !reflect.DeepEqual(test.refs, before) {
				t.Fatal("compiler reordered authored references")
			}
		})
	}
}

func TestCompileForeignKeyRequiresMatchingScalarTypes(t *testing.T) {
	for _, scalar := range []declaration.ScalarType{declaration.TypeBool, declaration.TypeBytes, declaration.TypeFloat64, declaration.TypeInt64, declaration.TypeString, declaration.TypeTimestamp, declaration.TypeUint64, declaration.TypeUUID} {
		t.Run(string(scalar), func(t *testing.T) {
			members := foreignKeyMembers(declaration.ConstraintPrimaryKey, []string{"a"}, []string{"a"}, false, false)
			members[0].Model.Tables[0].Columns = append([]declaration.Column(nil), members[0].Model.Tables[0].Columns...)
			members[1].Model.Tables[0].Columns[0].Type = scalar
			members[0].Model.Tables[0].Columns[0].Type = scalar
			members[0].Model.Tables[0].Columns[0].Nullable = true
			if _, err := compiler.CompileSchema(members); err != nil {
				t.Fatal("matching nullable source rejected", err)
			}
			members[0].Model.Tables[0].Columns[0].Type = declaration.TypeInt64
			if scalar == declaration.TypeInt64 {
				members[0].Model.Tables[0].Columns[0].Type = declaration.TypeUint64
			}
			if artifact, err := compiler.CompileSchema(members); !errors.Is(err, compiler.ErrSchemaCompilation) || artifact != (compiler.SchemaArtifact{}) || !strings.Contains(err.Error(), "parent-ref") {
				t.Fatalf("mismatched source type accepted: %#v, %v", artifact, err)
			}
		})
	}
}

func mixedForeignKeyMembers() []compiler.SchemaMember {
	members := foreignKeyMembers(declaration.ConstraintPrimaryKey, []string{"a", "b"}, []string{"b", "a"}, false, false)
	members[0].Model.Tables[0].Columns = append([]declaration.Column(nil), members[0].Model.Tables[0].Columns...)
	members[0].Model.Tables[0].Columns[0].Type = declaration.TypeString
	members[1].Model.Tables[0].Columns[1].Type = declaration.TypeString
	return members
}

func TestCompileForeignKeyPreservesColumnTypePairing(t *testing.T) {
	members := mixedForeignKeyMembers()
	if _, err := compiler.CompileSchema(members); err != nil {
		t.Fatal("permuted mixed-type FK rejected", err)
	}
	members[0].Model.Tables[0].Constraints[0].ReferencedCols = []string{"a", "b"}
	if artifact, err := compiler.CompileSchema(members); !errors.Is(err, compiler.ErrSchemaCompilation) || artifact != (compiler.SchemaArtifact{}) {
		t.Fatalf("mixed-type FK pairing ignored: %#v, %v", artifact, err)
	}
}

func TestCompileForeignKeyIndexesPrecedeConstraints(t *testing.T) {
	members := foreignKeyMembers("", []string{"a", "b"}, []string{"b", "a"}, true, true)
	first, err := compiler.CompileSchema(members)
	if err != nil {
		t.Fatal(err)
	}
	second, err := compiler.CompileSchema([]compiler.SchemaMember{members[1], members[0]})
	if err != nil || first != second {
		t.Fatal("member order changed schema", err)
	}
	assertForeignKeyIndexOrder(t, first.SQL)

	member := selfReferencingMember()
	artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/fk", compiler.MigrationHistory{})
	if err != nil || len(artifacts) != 1 {
		t.Fatal("self-referencing migration failed", err)
	}
	assertForeignKeyIndexOrder(t, artifacts[0].SQL)
}

func selfReferencingMember() compiler.SchemaMember {
	member := foreignKeyMembers("", []string{"a", "b"}, []string{"b", "a"}, true, true)[1]
	table := &member.Model.Tables[0]
	table.Constraints = []declaration.Constraint{{ID: "parent-ref", Kind: declaration.ConstraintForeignKey, Columns: []string{"b", "a"}, ReferencedTable: declaration.Ref{Symbol: "parents"}, ReferencedCols: []string{"b", "a"}}}
	member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
		Snapshot:   []declaration.MigrationSchema{{Namespace: member.Model.Namespace, Tables: member.Model.Tables}},
		Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "parents"}}},
	}}
	return member
}

func assertForeignKeyIndexOrder(t *testing.T, sql string) {
	t.Helper()
	index, foreignKey := strings.Index(sql, `CREATE UNIQUE INDEX "parent-key"`), strings.Index(sql, `ADD CONSTRAINT "parent-ref"`)
	if index < 0 || foreignKey < 0 || index > foreignKey {
		t.Fatalf("foreign key emitted before its target unique index:\n%s", sql)
	}
}

func TestCompileForeignKeyUsesFrozenMigrationKeys(t *testing.T) {
	member := selfReferencingMember()
	// A unique key in today's model must not rescue a keyless frozen target.
	member.Model.Migrations[0].Snapshot[0].Tables = append([]declaration.Table(nil), member.Model.Tables...)
	member.Model.Migrations[0].Snapshot[0].Tables[0].Indexes = nil
	if artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/fk", compiler.MigrationHistory{}); !errors.Is(err, compiler.ErrSchemaCompilation) || artifacts != nil {
		t.Fatalf("live key rescued frozen target: %#v, %v", artifacts, err)
	}
	for _, local := range []bool{false, true} {
		t.Run(map[bool]string{false: "imported", true: "local"}[local], func(t *testing.T) {
			members := foreignKeyIndexMigrationMembers(local)
			artifacts, err := compiler.CompileMigrations(members, "compiler/fk", compiler.MigrationHistory{})
			if err != nil || len(artifacts) != 1 {
				t.Fatal("preceding unique-index operation ignored", err)
			}
			assertForeignKeyIndexOrder(t, artifacts[0].SQL)
			for _, snapshot := range members[0].Model.Migrations[0].Snapshot {
				for _, table := range snapshot.Tables {
					if len(table.Indexes) != 0 {
						t.Fatal("index operation mutated frozen snapshot")
					}
				}
			}
			operations := members[0].Model.Migrations[0].Operations
			operations[0].Index.Unique = false
			if artifacts, err := compiler.CompileMigrations(members, "compiler/fk", compiler.MigrationHistory{}); !errors.Is(err, compiler.ErrSchemaCompilation) || artifacts != nil {
				t.Fatalf("ordinary index rescued FK: %#v, %v", artifacts, err)
			}
			operations[0].Index.Unique = true
			operations[0], operations[1] = operations[1], operations[0]
			if artifacts, err := compiler.CompileMigrations(members, "compiler/fk", compiler.MigrationHistory{}); !errors.Is(err, compiler.ErrSchemaCompilation) || artifacts != nil {
				t.Fatalf("future unique-index operation rescued FK: %#v, %v", artifacts, err)
			}
		})
	}
}

func foreignKeyIndexMigrationMembers(local bool) []compiler.SchemaMember {
	members := foreignKeyMembers("", nil, []string{"a", "b"}, false, false)
	members[0].Model.Migrations = []declaration.Migration{{ID: "child", Version: 1,
		Snapshot: []declaration.MigrationSchema{
			{Namespace: "children", Tables: members[0].Model.Tables},
			{Member: members[1].MemberID, Namespace: "parents", Tables: members[1].Model.Tables},
		},
		Operations: []declaration.MigrationOperation{
			{Kind: declaration.MigrationCreateIndex, Table: declaration.Ref{Member: members[1].MemberID, Symbol: "parents"}, Index: declaration.Index{ID: "parent-key", Columns: []string{"a", "b"}, Unique: true}},
			{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "children"}},
		},
	}}
	if local {
		members[0].Model.Imports = nil
		members[0].Model.Tables[0].Constraints[0].ReferencedTable.Member = ""
		members[0].Model.Tables = append(members[0].Model.Tables, members[1].Model.Tables...)
		item := &members[0].Model.Migrations[0]
		item.Snapshot = []declaration.MigrationSchema{{Namespace: "children", Tables: members[0].Model.Tables}}
		item.Operations[0].Table.Member = ""
		members = members[:1]
	}
	return members
}
