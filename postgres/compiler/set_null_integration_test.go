//go:build integration

package compiler_test

import (
	"os"
	"testing"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
)

func TestGeneratedNullAssignmentsPostgres(t *testing.T) {
	if os.Getenv("PLYSTRA_RUN_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set PLYSTRA_RUN_POSTGRES_INTEGRATION=1 for disposable PostgreSQL tests")
	}
	directory, analysis, response := analyzeNullFixture(t, "", "")
	writeAggregateArtifacts(t, directory, emitAggregateAccess(t, nullEmitRequest(t, analysis, response)))
	writeAggregateFile(t, directory, "checks/provider_integration_test.go", []byte(nullConsumerSource))
	var member compiler.SchemaMember
	for _, root := range response.Output.Roots {
		if root.MemberID == "catalog.records/v1" {
			member = compiler.SchemaMember{MemberID: root.MemberID, Resource: "database.primary", Model: root.Model}
		}
	}
	member.Model.Migrations = []declaration.Migration{{ID: "initial", Version: 1,
		Snapshot:   []declaration.MigrationSchema{{Namespace: member.Model.Namespace, Tables: member.Model.Tables}},
		Operations: []declaration.MigrationOperation{{Kind: declaration.MigrationCreateTable, Table: declaration.Ref{Symbol: "records"}}},
	}}
	artifacts, err := compiler.CompileMigrations([]compiler.SchemaMember{member}, "compiler/check", compiler.MigrationHistory{})
	if err != nil {
		t.Fatal(err)
	}
	for _, race := range []bool{false, true} {
		name := "normal"
		if race {
			name = "race"
		}
		t.Run(name, func(t *testing.T) {
			ctx, backend := checkDatabase(t)
			applyChecks(t, ctx, backend, artifacts)
			args := []string{"test", "-mod=mod", "-tags=integration"}
			if race {
				args = append(args, "-race")
			}
			args = append(args, "./checks", "-run", "^TestGeneratedNullAssignments$", "-count=1", "-timeout=60s")
			runAccessFixture(t, directory, args...)
		})
	}
}

const nullConsumerSource = `//go:build integration
package checks_test
import (
 "context"
 "errors"
 "reflect"
 "testing"
 "time"
 "example.com/nullfixture/contract"
 access "example.com/nullfixture/dataaccess/database.primary/providers/nullable.records/v1"
 "github.com/plystra/data/database"
 "github.com/plystra/data/postgres"
 "github.com/plystra/kernel/configuration"
)
func TestGeneratedNullAssignments(t *testing.T) {
 ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
 defer cancel()
 resolver, err := configuration.NewResolver(configuration.ResolverOptions{MaximumValueBytes: 4096})
 if err != nil { t.Fatal(err) }
 reference, err := configuration.NewEnvironmentReference("PLYSTRA_CHECK_DATABASE_URL")
 if err != nil { t.Fatal(err) }
 secret, err := resolver.Resolve(ctx, reference)
 if err != nil { t.Fatal("resolve test database secret failed") }
 backend, err := postgres.New(postgres.Config{URL: secret, MaxConnections: 2, HealthTimeout: 5*time.Second})
 if err != nil { t.Fatal(err) }
 if err := backend.Start(ctx); err != nil { t.Fatal(err) }
 defer backend.Stop(context.Background())
 provider, err := access.New(backend)
 if err != nil { t.Fatal(err) }
 var resource contract.Resource = provider
 assertNull := func(row contract.Row, err error, id, revision int64) {
  t.Helper()
  if err != nil || !reflect.DeepEqual(row, contract.Row{ID: id, Revision: revision}) { t.Fatalf("NULL row %d: %#v, %v", id, row, err) }
 }
 assertDefault := func(row contract.Row, err error, id, revision int64) {
  t.Helper()
  if err != nil || row.ID != id || row.Revision != revision || row.Flag == nil || !*row.Flag || row.Blob == nil || !reflect.DeepEqual(*row.Blob, []byte{255,0}) || row.Amount == nil || *row.Amount != 1.25 || row.Counter == nil || *row.Counter != -7 || row.Total == nil || *row.Total != ^uint64(0) || row.Label == nil || *row.Label != "default" || row.Token == nil || *row.Token != [16]byte{1,35,69,103,137,171,205,239,1,35,69,103,137,171,205,239} || row.Stamp == nil || !row.Stamp.Equal(time.Date(2026,10,26,3,0,0,0,time.UTC)) { t.Fatalf("default row %d: %#v, %v", id, row, err) }
 }
 for _, id := range []int64{1,2,5,6} {
  row, err := resource.InsertDefault(ctx, contract.Key{ID: id})
  assertDefault(row, err, id, 1)
 }
 row, err := resource.InsertNull(ctx, contract.Key{ID: 3})
 assertNull(row, err, 3, 1)
 row, err = resource.InsertZero(ctx, contract.Key{ID: 4})
 if err != nil || row.Flag == nil || *row.Flag || row.Blob == nil || len(*row.Blob) != 0 || row.Amount == nil || *row.Amount != 0 || row.Counter == nil || *row.Counter != 0 || row.Total == nil || *row.Total != 0 || row.Label == nil || *row.Label != "" || row.Token == nil || *row.Token != [16]byte{} || row.Stamp == nil || !row.Stamp.IsZero() { t.Fatalf("present zero values became NULL: %#v, %v", row, err) }
 row, err = resource.Clear(ctx, contract.Key{ID: 1})
 assertNull(row, err, 1, 2)
 row, err = resource.Get(ctx, contract.Key{ID: 1})
 assertNull(row, err, 1, 2)
 row, err = resource.Upsert(ctx, contract.Key{ID: 2})
 assertNull(row, err, 2, 1)
 row, err = resource.Upsert(ctx, contract.Key{ID: 7})
 assertNull(row, err, 7, 1)
 if n, err := resource.ClearCount(ctx, contract.Key{ID: 4}); err != nil || n != 1 { t.Fatalf("clear affected %d: %v", n, err) }
 row, err = resource.Get(ctx, contract.Key{ID: 4})
 assertNull(row, err, 4, 1)
 if n, err := resource.ClearCount(ctx, contract.Key{ID: 4}); err != nil || n != 1 { t.Fatalf("already NULL affected %d: %v", n, err) }
 if n, err := resource.ClearCount(ctx, contract.Key{ID: 999}); err != nil || n != 0 { t.Fatalf("missing row affected %d: %v", n, err) }
 row, err = resource.Planned(ctx, contract.Key{ID: 5})
 assertNull(row, err, 5, 2)
 row, err = resource.Rollback(ctx, contract.Key{ID: 6})
 if !errors.Is(err, database.ErrNotFound) || !reflect.DeepEqual(row, contract.Row{}) { t.Fatalf("failed plan published partial NULL result: %#v, %v", row, err) }
 row, err = resource.Get(ctx, contract.Key{ID: 6})
 assertDefault(row, err, 6, 1)
 row, err = resource.Clear(ctx, contract.Key{ID: 999})
 if !errors.Is(err, database.ErrNotFound) || !reflect.DeepEqual(row, contract.Row{}) { t.Fatalf("missing clear published output: %#v, %v", row, err) }
}
`
