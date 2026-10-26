package compiler_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestCompileMigrationsValidatesStaticTextDefaults(t *testing.T) {
	for _, location := range []string{"snapshot", "added column"} {
		for _, text := range []string{"safe", "before\x00after"} {
			t.Run(location+"/"+text, func(t *testing.T) {
				member := snapshotMember()
				column := declaration.Column{ID: "extra", Type: declaration.TypeString, Default: declaration.String(text)}
				if location == "snapshot" {
					table := &member.Model.Migrations[0].Snapshot[0].Tables[0]
					table.Columns = append(table.Columns, column)
				} else {
					member.Model.Migrations[0].Operations = append(member.Model.Migrations[0].Operations, declaration.MigrationOperation{Kind: declaration.MigrationAddColumn, Table: declaration.Ref{Symbol: "accounts"}, Column: column})
				}
				artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/text", compiler.MigrationHistory{})
				if strings.ContainsRune(text, 0) {
					if !errors.Is(err, compiler.ErrSchemaCompilation) || !strings.Contains(err.Error(), "NUL") || len(artifacts) != 0 {
						t.Fatalf("NUL migration default returned artifacts or wrong error: %#v, %v", artifacts, err)
					}
				} else if err != nil || len(artifacts) != 1 || !strings.Contains(artifacts[0].SQL, "DEFAULT 'safe'") {
					t.Fatalf("valid migration default rejected: %#v, %v", artifacts, err)
				}
			})
		}
	}
}
