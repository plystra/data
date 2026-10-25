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
