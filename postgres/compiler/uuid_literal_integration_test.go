//go:build integration

package compiler_test

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/database"
	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestPostgresUUIDLiteralsAndRollback(t *testing.T) {
	ctx, backend := checkDatabase(t)
	member := uuidLiteralSchemaMember()
	migrations, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/uuid", compiler.MigrationHistory{})
	if err != nil {
		t.Fatal(err)
	}
	applyChecks(t, ctx, backend, migrations)
	plans, err := compiler.CompilePlans([]compiler.SchemaMember{member})
	if err != nil {
		t.Fatal(err)
	}
	result, err := backend.Exec(ctx, plans[0].Plan)
	if err != nil || len(result.Statements) != 3 || len(result.Statements[2].Rows) != 2 {
		t.Fatalf("UUID default, INSERT or predicate: %#v, %v", result, err)
	}
	want := database.UUIDArgument([16]byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef, 0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef})
	for _, statement := range result.Statements {
		for _, row := range statement.Rows {
			if len(row) != 2 || row[0].Kind != want.Kind || row[0].UUID != want.UUID || row[1].Kind != database.ValueNull {
				t.Fatalf("UUID bytes or NULL changed: %#v", row)
			}
		}
	}
	failed, err := backend.Exec(ctx, plans[1].Plan)
	if !errors.Is(err, database.ErrBackend) || len(failed.Statements) != 0 {
		t.Fatalf("UUID CHECK accepted zero or returned partial result: %#v, %v", failed, err)
	}
	read := database.Plan{Statements: []database.Statement{plans[0].Plan.Statements[2]}}
	after, err := backend.Exec(ctx, read)
	if err != nil || len(after.Statements[0].Rows) != 2 {
		t.Fatal("UUID literal UPDATE survived later failure", err)
	}
	updated, err := backend.Exec(ctx, database.Plan{Statements: plans[1].Plan.Statements[:1]})
	if err != nil || len(updated.Statements[0].Rows) != 1 || updated.Statements[0].Rows[0][0].UUID != [16]byte{255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255} {
		t.Fatal("UUID literal UPDATE failed", err)
	}
}

func TestCompileUUIDLiteralProvidersPostgresIntegration(t *testing.T) {
	checkLiteralProviders(t, uuidLiteralSchemaMember, "package contract\nimport \"context\"\ntype Request struct{}\ntype Row struct { Identity [16]byte; Optional *[16]byte }\ntype Resource interface { Default(context.Context, Request) (Row, error); Insert(context.Context, Request) (Row, error); Read(context.Context, Request) ([]Row, error); Update(context.Context, Request) (Row, error) }\n", "uuidliteral")
}

func checkLiteralProviders(t *testing.T, makeMember func() compiler.SchemaMember, contract, fixture string) {
	t.Helper()
	for _, race := range []bool{false, true} {
		t.Run(strconv.FormatBool(race), func(t *testing.T) {
			ctx, backend := checkDatabase(t)
			member := makeMember()
			migrations, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/uuid", compiler.MigrationHistory{})
			if err != nil {
				t.Fatal(err)
			}
			applyChecks(t, ctx, backend, migrations)
			root := analyzer.Root{MemberID: member.MemberID, AccessID: "identities.access/v1", AccessPackage: "example.com/literalfixture/contract", AccessType: "Resource"}
			for index := range member.Model.Queries {
				query := &member.Model.Queries[index]
				if query.ID == "invalid" {
					continue
				}
				query.Method = map[string]string{"default": "Default", "insert": "Insert", "read": "Read", "update": "Update"}[query.ID]
				query.Cardinality = declaration.CardinalityExactlyOne
				if query.ID == "read" {
					query.Cardinality = declaration.CardinalityMany
				}
				for i := range query.Results {
					query.Results[i].GoField = map[string]string{"identity": "Identity", "optional": "Optional"}[query.Results[i].ID]
				}
				root.QueryMethods = append(root.QueryMethods, analyzer.QueryMethod{Name: query.Method, Cardinality: query.Cardinality, RequestPackage: root.AccessPackage, RequestType: "Request", RowPackage: root.AccessPackage, RowType: "Row"})
			}
			member.Model, err = (declaration.Member[struct{}]{Namespace: member.Model.Namespace, Tables: member.Model.Tables, Queries: member.Model.Queries, Plans: member.Model.Plans, Migrations: member.Model.Migrations}).Normalize()
			if err != nil {
				t.Fatal(err)
			}
			root.Model = member.Model
			artifacts, err := compiler.CompileAccessProviders([]compiler.SchemaMember{member}, []analyzer.Root{root})
			if err != nil {
				t.Fatal(err)
			}
			directory := t.TempDir()
			repository, err := filepath.Abs(filepath.Join("..", ".."))
			if err != nil {
				t.Fatal(err)
			}
			write := func(name string, data []byte) {
				t.Helper()
				path := filepath.Join(directory, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0644); err != nil {
					t.Fatal(err)
				}
			}
			write("go.mod", []byte("module example.com/literalfixture\n\ngo 1.26\n\nrequire github.com/plystra/data v0.0.0\n\nreplace github.com/plystra/data => "+strconv.Quote(filepath.ToSlash(repository))+"\n"))
			write("contract/contract.go", []byte(contract))
			for _, artifact := range artifacts {
				write(artifact.Path, []byte(artifact.Source))
			}
			data, err := os.ReadFile(filepath.Join("testdata", fixture, "provider_integration_test.go.txt"))
			if err != nil {
				t.Fatal(err)
			}
			write("providers/identities.records/v1/provider_integration_test.go", data)
			args := []string{"test", "-mod=mod"}
			if race {
				args = append(args, "-race")
			}
			args = append(args, "./providers/identities.records/v1", "-run", "^TestGenerated(UUID|Timestamp)Literals$", "-count=1", "-timeout=45s")
			runAccessFixture(t, directory, args...)
		})
	}
}
