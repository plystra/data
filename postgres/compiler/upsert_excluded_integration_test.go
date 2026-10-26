//go:build integration

package compiler_test

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestGeneratedUpsertExcludedTablePostgres(t *testing.T) {
	for _, race := range []bool{false, true} {
		name := "normal"
		if race {
			name = "race"
		}
		t.Run(name, func(t *testing.T) {
			ctx, backend := checkDatabase(t)
			member, _ := excludedUpsertFixture()
			member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
				Snapshot:   []declaration.MigrationSchema{{Namespace: member.Model.Namespace, Tables: member.Model.Tables}},
				Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "excluded"}}},
			}}
			artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/upsert", compiler.MigrationHistory{})
			if err != nil {
				t.Fatal(err)
			}
			applyChecks(t, ctx, backend, artifacts)
			directory := writeExcludedUpsertFixture(t)
			args := []string{"test", "-mod=mod", "-tags=integration"}
			if race {
				args = append(args, "-race")
			}
			args = append(args, "./providers/upserts.records/v1", "-run", "^TestGeneratedUpsertExcluded$", "-count=1", "-timeout=60s")
			runAccessFixture(t, directory, args...)
		})
	}
}

func writeExcludedUpsertFixture(t *testing.T) string {
	t.Helper()
	member, root := excludedUpsertFixture()
	artifacts, err := compiler.CompileAccessProviders([]compiler.SchemaMember{member}, []analyzer.Root{root})
	if err != nil || len(artifacts) != 1 {
		t.Fatal("upsert provider rejected", err)
	}
	directory := t.TempDir()
	repository, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, content []byte) {
		t.Helper()
		path := filepath.Join(directory, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", []byte("module example.com/upsertfixture\n\ngo 1.26\n\nrequire github.com/plystra/data v0.0.0\n\nreplace github.com/plystra/data => "+strconv.Quote(filepath.ToSlash(repository))+"\n"))
	write("contract/contract.go", []byte("package contract\nimport \"context\"\ntype Request struct{ ID int64; Label string }\ntype Row struct{ ID int64; Label string }\ntype Resource interface{ UpsertCount(context.Context, Request) (uint64, error); UpsertOne(context.Context, Request) (Row, error) }\n"))
	write(artifacts[0].Path, []byte(artifacts[0].Source))
	consumer, err := os.ReadFile("testdata/upsert-excluded/provider_integration_test.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	write("providers/upserts.records/v1/provider_integration_test.go", consumer)
	return directory
}
