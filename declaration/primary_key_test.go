package declaration_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
)

func TestNormalizePrimaryKeyCardinality(t *testing.T) {
	for _, test := range []struct {
		name  string
		keys  []declaration.Constraint
		valid bool
	}{
		{"keyless", nil, true},
		{"one composite key", []declaration.Constraint{{ID: "key", Kind: declaration.ConstraintPrimaryKey, Columns: []string{"other", "id"}}}, true},
		{"primary and unique", []declaration.Constraint{{ID: "key", Kind: declaration.ConstraintPrimaryKey, Columns: []string{"id"}}, {ID: "other-key", Kind: declaration.ConstraintUnique, Columns: []string{"other"}}}, true},
		{"different columns", []declaration.Constraint{{ID: "key", Kind: declaration.ConstraintPrimaryKey, Columns: []string{"id"}}, {ID: "other-key", Kind: declaration.ConstraintPrimaryKey, Columns: []string{"other"}}}, false},
		{"same columns", []declaration.Constraint{{ID: "key", Kind: declaration.ConstraintPrimaryKey, Columns: []string{"id"}}, {ID: "other-key", Kind: declaration.ConstraintPrimaryKey, Columns: []string{"id"}}}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, location := range []string{"current", "local snapshot", "imported snapshot"} {
				t.Run(location, func(t *testing.T) {
					table := declaration.Table{ID: "records", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}, {ID: "other", Type: declaration.TypeInt64}}, Constraints: test.keys}
					member := declaration.Member[declaration.NoAccess]{Namespace: "keys", Tables: []declaration.Table{table}}
					if location != "current" {
						snapshot := declaration.MigrationSchema{Namespace: "keys", Tables: []declaration.Table{table}}
						if location == "imported snapshot" {
							member.Imports = []string{"other.records/v1"}
							snapshot.Member = member.Imports[0]
						}
						member.Tables = nil
						member.Migrations = []declaration.Migration{{ID: "initial", Version: 1, Snapshot: []declaration.MigrationSchema{snapshot}, Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Member: snapshot.Member, Symbol: "records"}}}}}
					}
					_, err := member.Normalize()
					if test.valid {
						if err != nil {
							t.Fatal(err)
						}
						return
					}
					if !errors.Is(err, declaration.ErrInvalidSchema) || !strings.Contains(err.Error(), `table "records" has multiple primary keys`) {
						t.Fatalf("multiple primary keys accepted or lost table context: %v", err)
					}
					if _, err := member.Digest(); !errors.Is(err, declaration.ErrInvalidSchema) {
						t.Fatalf("invalid keys received a logical digest: %v", err)
					}
				})
			}
		})
	}
}

func TestNormalizeDistinctKeyColumns(t *testing.T) {
	for _, kind := range []declaration.ConstraintKind{declaration.ConstraintPrimaryKey, declaration.ConstraintUnique} {
		for _, valid := range []bool{false, true} {
			for _, location := range []string{"current", "local snapshot", "imported snapshot"} {
				name := string(kind) + "/" + location + "/repeated"
				columns := []string{"other", "id", "other"}
				if valid {
					name = string(kind) + "/" + location + "/distinct"
					columns = []string{"other", "id"}
				}
				t.Run(name, func(t *testing.T) {
					table := declaration.Table{ID: "records", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}, {ID: "other", Type: declaration.TypeInt64}},
						Constraints: []declaration.Constraint{{ID: "records-key", Kind: kind, Columns: columns}}}
					member := declaration.Member[declaration.NoAccess]{Namespace: "keys", Tables: []declaration.Table{table}}
					if location != "current" {
						snapshot := declaration.MigrationSchema{Namespace: "keys", Tables: []declaration.Table{table}}
						if location == "imported snapshot" {
							member.Imports = []string{"other.records/v1"}
							snapshot.Member = member.Imports[0]
						}
						member.Tables = nil
						member.Migrations = []declaration.Migration{{ID: "initial", Version: 1, Snapshot: []declaration.MigrationSchema{snapshot}, Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Member: snapshot.Member, Symbol: "records"}}}}}
					}
					normalized, err := member.Normalize()
					if valid {
						if err != nil {
							t.Fatal(err)
						}
						keys := normalized.Tables
						if location != "current" {
							keys = normalized.Migrations[0].Snapshot[0].Tables
						}
						if got := keys[0].Constraints[0].Columns; strings.Join(got, ",") != "other,id" || strings.Join(columns, ",") != "other,id" {
							t.Fatalf("authored key order changed: %v, %v", got, columns)
						}
						return
					}
					if !errors.Is(err, declaration.ErrInvalidSchema) || !strings.Contains(err.Error(), `table "records" constraint "records-key" repeats key column "other"`) {
						t.Fatalf("repeated key columns accepted or lost context: %v", err)
					}
					if _, err := member.Digest(); !errors.Is(err, declaration.ErrInvalidSchema) {
						t.Fatalf("invalid key received a logical digest: %v", err)
					}
				})
			}
		}
	}
}
