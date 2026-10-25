package compiler_test

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func identifierMember() compiler.SchemaMember {
	return compiler.SchemaMember{MemberID: "names.records/v1", Resource: "database.primary", Model: declaration.Model{
		Namespace: "names", Tables: []declaration.Table{{ID: "records", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}}}},
	}}
}

var invalidSchemaNameCases = []struct {
	name   string
	change func(*compiler.SchemaMember)
}{
	{"long table", func(m *compiler.SchemaMember) { m.Model.Tables[0].ID = strings.Repeat("t", 64) }},
	{"long column", func(m *compiler.SchemaMember) { m.Model.Tables[0].Columns[0].ID = strings.Repeat("c", 64) }},
	{"long check", func(m *compiler.SchemaMember) {
		m.Model.Tables[0].Constraints = []declaration.Constraint{{ID: strings.Repeat("c", 64), Kind: declaration.ConstraintCheck, Check: declaration.Predicate{Kind: declaration.PredicateGreater, Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Int64(0)}}}
	}},
	{"long key", func(m *compiler.SchemaMember) {
		m.Model.Tables[0].Constraints = []declaration.Constraint{{ID: strings.Repeat("k", 64), Kind: declaration.ConstraintPrimaryKey, Columns: []string{"id"}}}
	}},
	{"long index", func(m *compiler.SchemaMember) {
		m.Model.Tables[0].Indexes = []declaration.Index{{ID: strings.Repeat("i", 64), Columns: []string{"id"}}}
	}},
	{"table and index", func(m *compiler.SchemaMember) {
		m.Model.Tables[0].Indexes = []declaration.Index{{ID: "records", Columns: []string{"id"}}}
	}},
	{"table and key", func(m *compiler.SchemaMember) {
		m.Model.Tables[0].Constraints = []declaration.Constraint{{ID: "records", Kind: declaration.ConstraintPrimaryKey, Columns: []string{"id"}}}
	}},
	{"duplicate indexes", func(m *compiler.SchemaMember) {
		m.Model.Tables[0].Indexes = []declaration.Index{{ID: "by-id", Columns: []string{"id"}}, {ID: "by-id", Columns: []string{"id"}}}
	}},
	{"indexes across tables", func(m *compiler.SchemaMember) {
		m.Model.Tables[0].Indexes = []declaration.Index{{ID: "by-id", Columns: []string{"id"}}}
		other := m.Model.Tables[0]
		other.ID = "others"
		m.Model.Tables = append(m.Model.Tables, other)
	}},
	{"keys across tables", func(m *compiler.SchemaMember) {
		m.Model.Tables[0].Constraints = []declaration.Constraint{{ID: "by-id", Kind: declaration.ConstraintPrimaryKey, Columns: []string{"id"}}}
		m.Model.Tables = append(m.Model.Tables, declaration.Table{ID: "others", Columns: m.Model.Tables[0].Columns, Constraints: []declaration.Constraint{{ID: "by-id", Kind: declaration.ConstraintUnique, Columns: []string{"id"}}}})
	}},
	{"index and key", func(m *compiler.SchemaMember) {
		m.Model.Tables[0].Constraints = []declaration.Constraint{{ID: "by-id", Kind: declaration.ConstraintUnique, Columns: []string{"id"}}}
		m.Model.Tables[0].Indexes = []declaration.Index{{ID: "by-id", Columns: []string{"id"}}}
	}},
}

func TestCompileSchemaRejectsInvalidPhysicalNames(t *testing.T) {
	for _, test := range invalidSchemaNameCases {
		t.Run(test.name, func(t *testing.T) {
			member := identifierMember()
			test.change(&member)
			if artifact, err := compiler.CompileSchema([]compiler.SchemaMember{member}); !errors.Is(err, compiler.ErrSchemaCompilation) || artifact != (compiler.SchemaArtifact{}) {
				t.Fatalf("invalid physical name emitted: path=%q, error=%v", artifact.Path, err)
			}
			if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); !errors.Is(err, compiler.ErrQueryCompilation) || artifacts != nil {
				t.Fatalf("query compilation accepted an invalid physical schema: %v", err)
			}
		})
	}
}

func TestCompileIdentifiersKeepLogicalAndPhysicalLimitsSeparate(t *testing.T) {
	member := boundaryIdentifierMember()
	if _, err := compiler.CompileSchema([]compiler.SchemaMember{member}); err != nil {
		t.Fatal("63-byte schema identifier rejected", err)
	}
	if _, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err != nil {
		t.Fatal("63-byte alias or 128-byte logical query/result ID rejected", err)
	}
	if _, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/names", compiler.MigrationHistory{}); err != nil {
		t.Fatal("128-byte logical migration ID rejected", err)
	}
}

func boundaryIdentifierMember() compiler.SchemaMember {
	member := identifierMember()
	member.Model.Namespace = strings.Repeat("n", 63)
	table := &member.Model.Tables[0]
	table.ID = strings.Repeat("t", 63)
	table.Columns[0].ID = strings.Repeat("c", 63)
	table.Constraints = []declaration.Constraint{{ID: strings.Repeat("k", 63), Kind: declaration.ConstraintPrimaryKey, Columns: []string{table.Columns[0].ID}}}
	table.Constraints = append(table.Constraints,
		declaration.Constraint{ID: strings.Repeat("h", 63), Kind: declaration.ConstraintCheck, Check: declaration.Predicate{Kind: declaration.PredicateIsNotNull, Left: declaration.ColumnRef{Column: table.Columns[0].ID}}},
		declaration.Constraint{ID: strings.Repeat("f", 63), Kind: declaration.ConstraintForeignKey, Columns: []string{table.Columns[0].ID}, ReferencedTable: declaration.Ref{Symbol: table.ID}, ReferencedCols: []string{table.Columns[0].ID}},
	)
	table.Indexes = []declaration.Index{{ID: strings.Repeat("i", 63), Columns: []string{table.Columns[0].ID}}}
	alias, logical := strings.Repeat("a", 63), strings.Repeat("q", 128)
	member.Model.Queries = []declaration.Query{{ID: logical, Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: table.ID},
		Projection: []declaration.Projection{{Column: table.Columns[0].ID, Alias: alias}}, Results: []declaration.ResultField{{ID: logical, Source: alias, Type: declaration.TypeInt64}},
	}}
	member.Model.Migrations = []declaration.Migration{{ID: strings.Repeat("m", 128), Version: 1,
		Snapshot:   []declaration.MigrationSchema{{Namespace: member.Model.Namespace, Tables: member.Model.Tables}},
		Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: table.ID}}},
	}}
	return member
}

func TestCompileQueriesRejectsTruncatedOutputAliases(t *testing.T) {
	for _, operation := range []declaration.OperationKind{declaration.OperationSelect, declaration.OperationInsert, declaration.OperationUpdate, declaration.OperationDelete} {
		t.Run(string(operation), func(t *testing.T) {
			member := identifierMember()
			alias := strings.Repeat("a", 63)
			query := declaration.Query{ID: "read", Operation: operation, Table: declaration.Ref{Symbol: "records"}, Results: []declaration.ResultField{{ID: "id", Source: alias, Type: declaration.TypeInt64}}}
			projection := []declaration.Projection{{Column: "id", Alias: alias}}
			if operation == declaration.OperationSelect {
				query.Projection = projection
			} else {
				query.Returning = projection
				if operation != declaration.OperationDelete {
					query.Assignments = []declaration.Assignment{{Column: "id", Value: declaration.Int64(1)}}
				}
				if operation != declaration.OperationInsert {
					query.Predicate = declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Int64(1)}
				}
			}
			member.Model.Queries = []declaration.Query{query}
			if _, err := compiler.CompileQueries([]compiler.SchemaMember{member}); err != nil {
				t.Fatal("valid query setup rejected", err)
			}
			projection[0].Alias += "a"
			query.Results[0].Source += "a"
			if artifacts, err := compiler.CompileQueries([]compiler.SchemaMember{member}); !errors.Is(err, compiler.ErrQueryCompilation) || artifacts != nil {
				t.Fatalf("truncated output alias emitted: %v", err)
			}
		})
	}
}

func TestCompileSchemaNamesRespectPostgresScopes(t *testing.T) {
	if _, err := compiler.CompileSchema(scopedIdentifierMembers()); err != nil {
		t.Fatal("different schemas or table-local CHECK names incorrectly conflict", err)
	}
}

func scopedIdentifierMembers() []compiler.SchemaMember {
	left := identifierMember()
	left.Model.Tables[0].Indexes = []declaration.Index{{ID: "by-id", Columns: []string{"id"}}}
	left.Model.Tables[0].Constraints = []declaration.Constraint{{ID: "records", Kind: declaration.ConstraintCheck, Check: declaration.Predicate{Kind: declaration.PredicateIsNotNull, Left: declaration.ColumnRef{Column: "id"}}}}
	other := left.Model.Tables[0]
	other.ID, other.Indexes = "others", nil
	left.Model.Tables = append(left.Model.Tables, other)
	right := identifierMember()
	right.MemberID, right.Model.Namespace = "other.records/v1", "other"
	right.Model.Tables[0].Indexes = []declaration.Index{{ID: "by-id", Columns: []string{"id"}}}
	return []compiler.SchemaMember{left, right}
}

func TestCompileMigrationsRejectsInvalidPhysicalNames(t *testing.T) {
	for _, test := range invalidSchemaNameCases {
		t.Run(test.name, func(t *testing.T) {
			member := identifierMember()
			test.change(&member)
			item := declaration.Migration{ID: "initial", Version: 1, Snapshot: []declaration.MigrationSchema{{Namespace: member.Model.Namespace, Tables: member.Model.Tables}}}
			for _, table := range member.Model.Tables {
				item.Operations = append(item.Operations, declaration.MigrationOperation{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: table.ID}})
			}
			member.Model.Migrations = []declaration.Migration{item}
			if artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/names", compiler.MigrationHistory{}); !errors.Is(err, compiler.ErrSchemaCompilation) || artifacts != nil {
				t.Fatalf("invalid migration names emitted: %v", err)
			}
		})
	}
	for _, operation := range []declaration.MigrationOperation{
		{Kind: declaration.MigrationAddColumn, Column: declaration.Column{ID: strings.Repeat("c", 64), Type: declaration.TypeInt64}},
		{Kind: declaration.MigrationCreateIndex, Index: declaration.Index{ID: strings.Repeat("i", 64), Columns: []string{"id"}}},
		{Kind: declaration.MigrationCreateIndex, Index: declaration.Index{ID: "records", Columns: []string{"id"}}},
		{Kind: declaration.MigrationAddConstraint, Constraint: declaration.Constraint{ID: strings.Repeat("k", 64), Kind: declaration.ConstraintCheck, Check: declaration.Predicate{Kind: declaration.PredicateIsNotNull, Left: declaration.ColumnRef{Column: "id"}}}},
	} {
		t.Run(string(operation.Kind)+"/"+operation.Index.ID, func(t *testing.T) {
			member := identifierMember()
			operation.Table = declaration.Ref{Symbol: "records"}
			member.Model.Migrations = []declaration.Migration{{ID: "change", Version: 1,
				Snapshot: []declaration.MigrationSchema{{Namespace: member.Model.Namespace, Tables: member.Model.Tables}}, Operations: []declaration.MigrationOperation{operation},
			}}
			if artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/names", compiler.MigrationHistory{}); !errors.Is(err, compiler.ErrSchemaCompilation) || artifacts != nil {
				t.Fatalf("invalid additive identifier emitted: %v", err)
			}
		})
	}
}

func TestCompileMigrationsValidatesOnlyEmittedSnapshotNames(t *testing.T) {
	member := identifierMember()
	table := member.Model.Tables[0]
	long := strings.Repeat("l", 128)
	table.Columns = append(table.Columns, declaration.Column{ID: long, Type: declaration.TypeInt64})
	table.Constraints = []declaration.Constraint{{ID: long, Kind: declaration.ConstraintCheck, Check: declaration.Predicate{Kind: declaration.PredicateIsNotNull, Left: declaration.ColumnRef{Column: "id"}}}}
	index := declaration.Index{ID: "new-index", Columns: []string{"id"}}
	table.Indexes = []declaration.Index{{ID: long, Columns: []string{"id"}}, index}
	member.Model.Migrations = []declaration.Migration{{ID: "change", Version: 1,
		Snapshot: []declaration.MigrationSchema{{Namespace: "names", Tables: []declaration.Table{table, {ID: long, Columns: []declaration.Column{{ID: long, Type: declaration.TypeInt64}}}}}},
		Operations: []declaration.MigrationOperation{
			{Kind: declaration.MigrationAddColumn, Table: declaration.Ref{Symbol: "records"}, Column: declaration.Column{ID: "added", Type: declaration.TypeInt64, Nullable: true}},
			{Kind: declaration.MigrationCreateIndex, Table: declaration.Ref{Symbol: "records"}, Index: index},
			{Kind: declaration.MigrationAddConstraint, Table: declaration.Ref{Symbol: "records"}, Constraint: declaration.Constraint{ID: "valid", Kind: declaration.ConstraintCheck, Check: declaration.Predicate{Kind: declaration.PredicateIsNotNull, Left: declaration.ColumnRef{Column: "id"}}}},
		},
	}}
	// Current live tables and unrelated frozen names are not this migration's SQL.
	member.Model.Tables[0].ID = long
	artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/names", compiler.MigrationHistory{})
	if err != nil || len(artifacts) != 1 || strings.Contains(artifacts[0].SQL, long) {
		t.Fatalf("unused snapshot names rejected or emitted: %v", err)
	}
	for _, kind := range []declaration.MigrationOperationKind{declaration.MigrationCreateIndex, declaration.MigrationAddConstraint} {
		item := &member.Model.Migrations[0]
		if kind == declaration.MigrationCreateIndex {
			item.Operations = []declaration.MigrationOperation{{Kind: kind, Table: declaration.Ref{Symbol: "records"}, Index: declaration.Index{ID: "long-ref", Columns: []string{long}}}}
		} else {
			item.Operations = []declaration.MigrationOperation{{Kind: kind, Table: declaration.Ref{Symbol: "records"}, Constraint: declaration.Constraint{ID: "long-ref", Kind: declaration.ConstraintCheck, Check: declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Right: declaration.ColumnRef{Column: long}}}}}
		}
		if artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/names", compiler.MigrationHistory{}); !errors.Is(err, compiler.ErrSchemaCompilation) || artifacts != nil {
			t.Fatalf("referenced long snapshot column emitted: %v", err)
		}
	}
}

func TestCompileMigrationForeignKeyIdentifierScope(t *testing.T) {
	for _, test := range []string{"boundary", "long FK", "long target table", "long target column", "unused key ID", "unused index ID"} {
		t.Run(test, func(t *testing.T) {
			members := foreignKeyMembers(declaration.ConstraintUnique, []string{"a"}, []string{"a"}, false, false)
			child, parent := &members[0].Model.Tables[0], &members[1].Model.Tables[0]
			fk := &child.Constraints[0]
			long := strings.Repeat("l", 128)
			switch test {
			case "long FK":
				fk.ID = long
			case "long target table":
				parent.ID, fk.ReferencedTable.Symbol = long, long
			case "long target column":
				parent.Columns[0].ID, parent.Constraints[0].Columns[0], fk.ReferencedCols[0] = long, long, long
			case "unused key ID":
				parent.Constraints[0].ID = long
			case "unused index ID":
				parent.Constraints = nil
				parent.Indexes = []declaration.Index{{ID: long, Columns: []string{"a"}, Unique: true}}
			}
			members[0].Model.Migrations = []declaration.Migration{{ID: "create", Version: 1,
				Snapshot: []declaration.MigrationSchema{
					{Namespace: "children", Tables: members[0].Model.Tables},
					{Member: members[1].MemberID, Namespace: "parents", Tables: members[1].Model.Tables},
				},
				Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: child.ID}}},
			}}
			artifacts, err := compiler.CompileMigrations(members, "compiler/names", compiler.MigrationHistory{})
			if strings.HasPrefix(test, "long ") {
				if !errors.Is(err, compiler.ErrSchemaCompilation) || artifacts != nil {
					t.Fatalf("invalid referenced name emitted: %v", err)
				}
			} else if err != nil || len(artifacts) != 1 || strings.Contains(artifacts[0].SQL, long) {
				t.Fatalf("unused target key name rejected or emitted: %v", err)
			}
		})
	}
}

func TestCompileMigrationsRejectsDuplicateEmittedRelations(t *testing.T) {
	for _, test := range []string{"table", "index", "table index"} {
		t.Run(test, func(t *testing.T) {
			member := identifierMember()
			index := declaration.Index{ID: "by-id", Columns: []string{"id"}}
			operation := declaration.MigrationOperation{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "records"}}
			if test == "index" {
				operation.Kind, operation.Index = declaration.MigrationCreateIndex, index
			}
			operations := []declaration.MigrationOperation{operation, operation}
			if test == "table index" {
				member.Model.Tables[0].Indexes = []declaration.Index{index}
				operations[1].Kind, operations[1].Index = declaration.MigrationCreateIndex, index
			}
			member.Model.Migrations = []declaration.Migration{{ID: "create", Version: 1,
				Snapshot: []declaration.MigrationSchema{{Namespace: "names", Tables: member.Model.Tables}}, Operations: operations,
			}}
			if artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/names", compiler.MigrationHistory{}); !errors.Is(err, compiler.ErrSchemaCompilation) || artifacts != nil || !strings.Contains(err.Error(), "relation") {
				t.Fatalf("duplicate emitted relation accepted: %v", err)
			}
		})
	}
}

func TestCompileMigrationsRetainsHistoricalLongIdentifiers(t *testing.T) {
	member, history := identifierHistoryFixture(t)
	if artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/new", compiler.MigrationHistory{}); !errors.Is(err, compiler.ErrSchemaCompilation) || artifacts != nil {
		t.Fatalf("fresh long identifier accepted: %v", err)
	}
	artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/new", history)
	if err != nil || !reflect.DeepEqual(artifacts, history.Artifacts) {
		t.Fatalf("historical SQL or compiler identity changed: %v", err)
	}
}

func identifierHistoryFixture(t *testing.T) (compiler.SchemaMember, compiler.MigrationHistory) {
	t.Helper()
	// Captured through the public compiler at SourceCommit, before physical-name
	// validation. Retention must not recompile these historical SQL bytes.
	data, err := os.ReadFile("testdata/identifier-history.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		SourceCommit string
		Member       compiler.SchemaMember
		History      compiler.MigrationHistory
	}
	if err := json.Unmarshal(data, &fixture); err != nil || len(fixture.History.Artifacts) != 1 || fixture.SourceCommit == "" || fixture.History.Artifacts[0].Definition.Compiler != "data@"+fixture.SourceCommit {
		t.Fatal("invalid captured historical fixture", err)
	}
	return fixture.Member, fixture.History
}
