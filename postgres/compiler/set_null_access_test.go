package compiler_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/project"
	"github.com/plystra/data/protocol"
)

func TestGeneratedNullAssignmentsBuildFromSource(t *testing.T) {
	directory, analysis, response := analyzeNullFixture(t, "", "")
	request := nullEmitRequest(t, analysis, response)
	emitted := emitAggregateAccess(t, request)
	if repeated := emitAggregateAccess(t, request); !reflect.DeepEqual(emitted, repeated) {
		t.Fatal("NULL emission changed on repetition")
	}
	queries := 0
	for _, artifact := range emitted.Output.Artifacts {
		if artifact.Query != nil && (artifact.Query.Operation == "insert" || artifact.Query.Operation == "update") && strings.Contains(string(artifact.Bytes), "NULL") {
			queries++
		}
	}
	if queries != 4 {
		t.Fatalf("NULL query inventory = %d, want 4", queries)
	}
	writeAggregateArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")
}

func TestGeneratedNullAssignmentsRejectInvalidSource(t *testing.T) {
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{"nullable imported primary key", `ID: "id", Type: "int64"`, `ID: "id", Type: "int64", Nullable: true`, analyzer.CodeInvalidRootShape},
		{"required imported target", `ID: "label", Type: "string", Nullable: true`, `ID: "label", Type: "string", Nullable: false`, analyzer.CodeTypeCheck},
		{"missing column", `Column: "label", SetNull: true`, `Column: "missing", SetNull: true`, analyzer.CodeUnresolvedReference},
		{"mixed value", `Column: "label", SetNull: true`, `Column: "label", SetNull: true, Value: declaration.Value{Kind: "string", Set: true}`, analyzer.CodeInvalidRootShape},
		{"mixed increment", `Column: "label", SetNull: true`, `Column: "label", SetNull: true, Increment: true`, analyzer.CodeInvalidRootShape},
		{"wrong result nullability", `Label *string`, `Label string`, analyzer.CodeAccessContractMismatch},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, analysis, response := analyzeNullFixture(t, test.from, test.to)
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatal("invalid NULL assignment source accepted")
			}
			found := false
			for _, diagnostic := range response.Diagnostics {
				found = found || diagnostic.Code == test.code
			}
			if !found {
				t.Fatalf("missing %s: %#v", test.code, response.Diagnostics)
			}
			assignments, configured := nullAssignments()
			request, err := project.PrepareEmitRequest("example.com/nullfixture", analysis, response, assignments, configured)
			var rejected *project.EmitAnalysisError
			if !errors.As(err, &rejected) || request.Schema != "" {
				t.Fatalf("invalid NULL assignment reached emission: %s, %v", request.Schema, err)
			}
		})
	}
}

func analyzeNullFixture(t *testing.T, from, to string) (string, protocol.AnalyzeRequest, protocol.AnalyzeResponse) {
	t.Helper()
	fixture := t.TempDir()
	contract, members := nullFixtureSources()
	for name, content := range map[string]string{"contract.go.txt": contract, "members.go.txt": members} {
		if err := os.WriteFile(filepath.Join(fixture, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return analyzeQuerySourceFixture(t, fixture, "set-null", "example.com/nullfixture", from, to)
}

func nullAssignments() ([]project.Assignment, project.ConfiguredResources) {
	return []project.Assignment{
			{MemberID: "nullable.records/v1", Resource: "database.primary", Access: "access.nullable"},
			{MemberID: "catalog.records/v1", Resource: "database.primary"},
		}, project.ConfiguredResources{ModulePath: "example.com/nullfixture", Instances: []project.ConfiguredResource{
			{Name: "access.nullable", Provider: "example.com/nullfixture/dataaccess.New", SourcePath: "plystra.yaml", SourceLine: 3, SourceColumn: 7},
			{Name: "database.primary", Provider: "github.com/plystra/data/postgres.New", SourcePath: "plystra.yaml", SourceLine: 5, SourceColumn: 7, ProviderVisible: true, ResourceID: "data.database/v1"},
		}}
}

func nullEmitRequest(t *testing.T, analysis protocol.AnalyzeRequest, response protocol.AnalyzeResponse) protocol.EmitRequest {
	t.Helper()
	assignments, configured := nullAssignments()
	request, err := project.PrepareEmitRequest("example.com/nullfixture", analysis, response, assignments, configured)
	if err != nil {
		t.Fatal(err)
	}
	return request
}

func nullFixtureSources() (string, string) {
	contract := `package contract
import ("context"; "time")
//plystra:resource nullable.access/v1
type Resource interface {
 Get(context.Context, Key) (Row, error)
 InsertDefault(context.Context, Key) (Row, error)
 InsertNull(context.Context, Key) (Row, error)
 InsertZero(context.Context, Key) (Row, error)
 Clear(context.Context, Key) (Row, error)
 ClearCount(context.Context, Key) (uint64, error)
 Upsert(context.Context, Key) (Row, error)
 Planned(context.Context, Key) (Row, error)
 Rollback(context.Context, Key) (Row, error)
}
type Key struct { ID int64 }
type Row struct { ID int64; Revision int64;
`
	columns := `declaration.Column{ID: "id", Type: "int64"}, declaration.Column{ID: "revision", Type: "int64", Default: declaration.Value{Kind: "int64", Set: true, Int64: 1}},`
	projection := `declaration.Projection{Column: "id"}, declaration.Projection{Column: "revision"},`
	results := `declaration.ResultField{ID: "id", Source: "id", GoField: "ID", Type: "int64"}, declaration.ResultField{ID: "revision", Source: "revision", GoField: "Revision", Type: "int64"},`
	outputs := `declaration.PlanOutput{Statement: "write", Result: "id", GoField: "ID"}, declaration.PlanOutput{Statement: "write", Result: "revision", GoField: "Revision"},`
	clear, zero, conflict := "", "", ""
	for _, scalar := range []struct{ name, field, kind, goType, payload, zero string }{
		{"flag", "Flag", "bool", "bool", "Bool: true", "Bool: false"},
		{"blob", "Blob", "bytes", "[]byte", `Bytes: "ff00"`, `Bytes: ""`},
		{"amount", "Amount", "float64", "float64", "Float64: 1.25", "Float64: 0"},
		{"counter", "Counter", "int64", "int64", "Int64: -7", "Int64: 0"},
		{"total", "Total", "uint64", "uint64", "Uint64: 18446744073709551615", "Uint64: 0"},
		{"label", "Label", "string", "string", `String: "default"`, `String: ""`},
		{"token", "Token", "uuid", "[16]byte", `String: "01234567-89ab-cdef-0123-456789abcdef"`, `String: "00000000-0000-0000-0000-000000000000"`},
		{"stamp", "Stamp", "timestamp", "time.Time", `String: "2026-10-26T12:00:00+09:00"`, `String: "0001-01-01T00:00:00Z"`},
	} {
		contract += fmt.Sprintf("%s *%s;\n", scalar.field, scalar.goType)
		columns += fmt.Sprintf("declaration.Column{ID: %q, Type: %q, Nullable: true, Default: declaration.Value{Kind: %q, Set: true, %s}},", scalar.name, scalar.kind, scalar.kind, scalar.payload)
		projection += fmt.Sprintf("declaration.Projection{Column: %q},", scalar.name)
		results += fmt.Sprintf("declaration.ResultField{ID: %q, Source: %q, GoField: %q, Type: %q, Nullable: true},", scalar.name, scalar.name, scalar.field, scalar.kind)
		outputs += fmt.Sprintf("declaration.PlanOutput{Statement: \"write\", Result: %q, GoField: %q},", scalar.name, scalar.field)
		clear += fmt.Sprintf("declaration.Assignment{Column: %q, SetNull: true},", scalar.name)
		zero += fmt.Sprintf("declaration.Assignment{Column: %q, Value: declaration.Value{Kind: %q, Set: true, %s}},", scalar.name, scalar.kind, scalar.zero)
		conflict += fmt.Sprintf("%q,", scalar.name)
	}
	contract += "}\n"
	parameters := `[]declaration.Parameter{{ID: "id", GoField: "ID", Type: "int64"}}`
	id := `declaration.Assignment{Column: "id", Value: declaration.Value{Kind: "int64", Set: true, Parameter: "id"}},`
	predicate := `declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Kind: "int64", Set: true, Parameter: "id"}}`
	query := func(id, method, operation, assignments, extra string) string {
		return fmt.Sprintf(`{ID: %q, Method: %q, Operation: %q, Cardinality: "exactly_one", Table: declaration.Ref{Member: "catalog.records/v1", Symbol: "records"}, Parameters: %s, Assignments: []declaration.Assignment{%s}, Returning: []declaration.Projection{%s}, Results: []declaration.ResultField{%s}, %s},`, id, method, operation, parameters, assignments, projection, results, extra)
	}
	members := `package model
import ("example.com/nullfixture/contract"; "github.com/plystra/data/declaration")
//plystra:data nullable.records/v1
var Nullable = declaration.Member[contract.Resource]{Namespace: "nullable", Imports: []string{"catalog.records/v1"}, Queries: []declaration.Query{
`
	members += fmt.Sprintf(`{ID: "get", Method: "Get", Operation: "select", Cardinality: "exactly_one", Table: declaration.Ref{Member: "catalog.records/v1", Symbol: "records"}, Parameters: %s, Projection: []declaration.Projection{%s}, Results: []declaration.ResultField{%s}, Predicate: %s},`, parameters, projection, results, predicate)
	members += query("insert-default", "InsertDefault", "insert", id, "")
	members += query("insert-null", "InsertNull", "insert", id+clear, "")
	members += query("insert-zero", "InsertZero", "insert", id+zero, "")
	members += query("clear", "Clear", "update", clear+`declaration.Assignment{Column: "revision", Increment: true},`, "Predicate: "+predicate)
	members += fmt.Sprintf(`{ID: "clear-count", Method: "ClearCount", Operation: "update", Cardinality: "none", Table: declaration.Ref{Member: "catalog.records/v1", Symbol: "records"}, Parameters: %s, Assignments: []declaration.Assignment{%s}, Predicate: %s},`, parameters, clear, predicate)
	members += query("upsert", "Upsert", "insert", id+clear, `Conflict: declaration.Conflict{Constraint: "records-pk", Action: "do-update", UpdateColumns: []string{`+conflict+`}}`)
	members += "}, Plans: []declaration.Plan{"
	for _, plan := range []struct{ id, method string }{{"planned", "Planned"}, {"rollback", "Rollback"}} {
		members += fmt.Sprintf(`{ID: %q, Method: %q, Parameters: %s, Statements: []declaration.PlanStatement{{ID: "write", Query: declaration.Ref{Symbol: "clear"}, Cardinality: "exactly_one", Affected: declaration.AffectedRows{Set: true, Min: 1, Max: 1}, Bindings: []declaration.PlanBinding{{Parameter: "id", FromParameter: "id"}}},`, plan.id, plan.method, parameters)
		if plan.id == "rollback" {
			members += `{ID: "missing", Query: declaration.Ref{Symbol: "get"}, Cardinality: "exactly_one", Bindings: []declaration.PlanBinding{{Parameter: "id", Value: declaration.Value{Kind: "int64", Set: true, Int64: 999}}}},`
		}
		members += "}, Outputs: []declaration.PlanOutput{" + outputs + "}},"
	}
	members += "}}\n//plystra:data catalog.records/v1\nvar Catalog = declaration.Member[declaration.NoAccess]{Namespace: \"catalog\", Tables: []declaration.Table{{ID: \"records\", Columns: []declaration.Column{" + columns + "}, Constraints: []declaration.Constraint{{ID: \"records-pk\", Kind: \"primary-key\", Columns: []string{\"id\"}}}}}}\n"
	members += "func init() { panic(\"declaration initialization must not execute\") }\n"
	return contract, members
}
