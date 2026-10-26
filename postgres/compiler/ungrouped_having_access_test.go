package compiler_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/project"
	"github.com/plystra/data/protocol"
)

func TestGeneratedUngroupedHavingBuildsFromSource(t *testing.T) {
	directory, analysis, response := analyzeUngroupedHaving(t, "", "")
	request := ungroupedHavingEmitRequest(t, analysis, response)
	emitted := emitAggregateAccess(t, request)
	if repeated := emitAggregateAccess(t, request); !reflect.DeepEqual(emitted, repeated) {
		t.Fatal("ungrouped HAVING emission changed on repetition")
	}
	guards := 0
	for _, artifact := range emitted.Output.Artifacts {
		if artifact.Query != nil && strings.Contains(string(artifact.Bytes), " HAVING ") {
			guards++
			if strings.Contains(string(artifact.Bytes), " GROUP BY ") || len(artifact.Query.GroupBy) != 0 {
				t.Fatal("ungrouped HAVING gained an implicit grouping")
			}
		}
	}
	if guards != 5 {
		t.Fatalf("ungrouped HAVING query inventory = %d, want 5", guards)
	}
	writeAggregateArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")
}

func TestGeneratedUngroupedHavingRejectsInvalidSource(t *testing.T) {
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{"wrong HAVING scalar", `Kind: "less-equal", Left: declaration.ColumnRef{Column: "present"}`, `Kind: "less-equal", Left: declaration.ColumnRef{Column: "amount"}`, analyzer.CodeTypeCheck},
		{"wrong request field", `Expected int64`, `Expected string`, analyzer.CodeAccessContractMismatch},
		{"wrong nullable result", `Minimum *int64`, `Minimum int64`, analyzer.CodeAccessContractMismatch},
		{"hidden output operand", `Kind: "less-equal", Left: declaration.ColumnRef{Column: "present"}, Right: declaration.ColumnRef{Column: "rows"}`, `Kind: "less-equal", Left: declaration.ColumnRef{Column: "present"}, Right: declaration.ColumnRef{Column: "rows"}, Value: declaration.Value{Parameter: "expected"}`, analyzer.CodeInvalidRootShape},
		{"qualified HAVING output", `Kind: "is-null", Left: declaration.ColumnRef{Column: "minimum"}`, `Kind: "is-null", Left: declaration.ColumnRef{Table: declaration.Ref{Symbol: "records"}, Column: "minimum"}`, analyzer.CodeInvalidRootShape},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, analysis, response := analyzeUngroupedHaving(t, test.from, test.to)
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatal("invalid ungrouped HAVING source accepted")
			}
			found := false
			for _, diagnostic := range response.Diagnostics {
				found = found || diagnostic.Code == test.code
			}
			if !found {
				t.Fatalf("missing %s: %#v", test.code, response.Diagnostics)
			}
			assignments, resources := ungroupedHavingAssignments()
			request, err := project.PrepareEmitRequest("example.com/havingfixture", analysis, response, assignments, resources)
			var rejected *project.EmitAnalysisError
			if !errors.As(err, &rejected) || request.Schema != "" {
				t.Fatalf("invalid source reached emission: %s, %v", request.Schema, err)
			}
		})
	}
}

func analyzeUngroupedHaving(t *testing.T, from, to string) (string, protocol.AnalyzeRequest, protocol.AnalyzeResponse) {
	t.Helper()
	fixture := t.TempDir()
	writeAggregateFile(t, fixture, "contract.go.txt", []byte(ungroupedHavingContract))
	var queries strings.Builder
	for _, method := range []struct{ name, cardinality string }{{"Required", "exactly_one"}, {"Optional", "zero_or_one"}, {"Many", "many"}, {"Joined", "zero_or_one"}} {
		table := `declaration.Ref{Member: "metrics.member/v1", Symbol: "records"}`
		joins := ""
		column := ""
		predicateColumn := "scope"
		if method.name == "Joined" {
			table = `declaration.Ref{Symbol: "scopes"}`
			joins = `Joins: []declaration.Join{{Kind: "left", Table: declaration.Ref{Member: "metrics.member/v1", Symbol: "records"}, On: declaration.JoinCondition{
			 Left: declaration.ColumnRef{Table: declaration.Ref{Symbol: "scopes"}, Column: "id"}, Right: declaration.ColumnRef{Table: declaration.Ref{Member: "metrics.member/v1", Symbol: "records"}, Column: "scope"}}}},`
			column = `Table: declaration.Ref{Member: "metrics.member/v1", Symbol: "records"}, Column: "id",`
			predicateColumn = "id"
		}
		fmt.Fprintf(&queries, ungroupedHavingQuery, strings.ToLower(method.name), method.name, method.cardinality, table, joins, predicateColumn, column)
	}
	writeAggregateFile(t, fixture, "members.go.txt", []byte(strings.Replace(ungroupedHavingMembers, "QUERY_DECLARATIONS", queries.String(), 1)))
	return analyzeQuerySourceFixture(t, fixture, "ungrouped-having", "example.com/havingfixture", from, to)
}

func ungroupedHavingAssignments() ([]project.Assignment, project.ConfiguredResources) {
	return []project.Assignment{
			{MemberID: "checks.member/v1", Resource: "database.primary", Access: "access.checks"},
			{MemberID: "metrics.member/v1", Resource: "database.primary"},
		}, project.ConfiguredResources{ModulePath: "example.com/havingfixture", Instances: []project.ConfiguredResource{
			{Name: "access.checks", Provider: "example.com/havingfixture/dataaccess.New", SourcePath: "plystra.yaml", SourceLine: 3, SourceColumn: 7},
			{Name: "database.primary", Provider: "github.com/plystra/data/postgres.New", SourcePath: "plystra.yaml", SourceLine: 5, SourceColumn: 7, ProviderVisible: true, ResourceID: "data.database/v1"},
		}}
}

func ungroupedHavingEmitRequest(t *testing.T, analysis protocol.AnalyzeRequest, response protocol.AnalyzeResponse) protocol.EmitRequest {
	t.Helper()
	assignments, resources := ungroupedHavingAssignments()
	request, err := project.PrepareEmitRequest("example.com/havingfixture", analysis, response, assignments, resources)
	if err != nil {
		t.Fatal(err)
	}
	return request
}

const ungroupedHavingContract = `package contract
import "context"
//plystra:resource checks.access/v1
type Resource interface {
 Required(context.Context, Request) (Summary, error)
 Optional(context.Context, Request) (*Summary, error)
 Many(context.Context, Request) ([]Summary, error)
 Joined(context.Context, Request) (*Summary, error)
 Write(context.Context, WriteRequest) (Written, error)
 Get(context.Context, Key) (*Written, error)
}
type Request struct { Scope int64; Expected int64; Threshold int64 }
type Summary struct { Rows int64; Present int64; Minimum *int64; Maximum *int64; Amount *float64 }
type WriteRequest struct { ID int64; Scope int64; Expected int64 }
type Written struct { ID int64; Observed int64 }
type Key struct { ID int64 }
`

const ungroupedHavingQuery = `{ID: "%s", Method: "%s", Cardinality: "%s", Operation: "select", Table: %s, %s
 Parameters: []declaration.Parameter{{ID: "scope", Type: "int64", GoField: "Scope"}, {ID: "expected", Type: "int64", GoField: "Expected"}, {ID: "threshold", Type: "int64", GoField: "Threshold"}},
 Predicate: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "%s"}, Value: declaration.Value{Kind: "int64", Set: true, Parameter: "scope"}},
 Projection: []declaration.Projection{
  {Aggregate: "count", %s Alias: "rows"},
  {Aggregate: "count", Table: declaration.Ref{Member: "metrics.member/v1", Symbol: "records"}, Column: "score", Alias: "present"},
  {Aggregate: "min", Table: declaration.Ref{Member: "metrics.member/v1", Symbol: "records"}, Column: "score", Alias: "minimum"},
  {Aggregate: "max", Table: declaration.Ref{Member: "metrics.member/v1", Symbol: "records"}, Column: "score", Alias: "maximum"},
  {Aggregate: "sum", Table: declaration.Ref{Member: "metrics.member/v1", Symbol: "records"}, Column: "amount", Alias: "amount"}},
 Results: []declaration.ResultField{
  {ID: "rows", Source: "rows", Type: "int64", GoField: "Rows"}, {ID: "present", Source: "present", Type: "int64", GoField: "Present"},
  {ID: "minimum", Source: "minimum", Type: "int64", Nullable: true, GoField: "Minimum"},
  {ID: "maximum", Source: "maximum", Type: "int64", Nullable: true, GoField: "Maximum"},
  {ID: "amount", Source: "amount", Type: "float64", Nullable: true, GoField: "Amount"}},
 Having: declaration.Predicate{Kind: "and", Items: []declaration.Predicate{
  {Kind: "equal", Left: declaration.ColumnRef{Column: "rows"}, Value: declaration.Value{Kind: "int64", Set: true, Parameter: "expected"}},
  {Kind: "less-equal", Left: declaration.ColumnRef{Column: "present"}, Right: declaration.ColumnRef{Column: "rows"}},
  {Kind: "or", Items: []declaration.Predicate{
   {Kind: "is-null", Left: declaration.ColumnRef{Column: "minimum"}},
   {Kind: "greater-equal", Left: declaration.ColumnRef{Column: "minimum"}, Value: declaration.Value{Kind: "int64", Set: true, Parameter: "threshold"}}}}}},
},
`

const ungroupedHavingMembers = `package model
import (
 "example.com/havingfixture/contract"
 "github.com/plystra/data/declaration"
)
//plystra:data checks.member/v1
var Checks = declaration.Member[contract.Resource]{Namespace: "checks", Imports: []string{"metrics.member/v1"},
 Tables: []declaration.Table{
  {ID: "scopes", Columns: []declaration.Column{{ID: "id", Type: "int64"}}},
  {ID: "receipts", Columns: []declaration.Column{{ID: "id", Type: "int64"}, {ID: "observed", Type: "int64", Default: declaration.Value{Kind: "int64", Set: true, Int64: -1}}},
   Constraints: []declaration.Constraint{{ID: "pk", Kind: "primary-key", Columns: []string{"id"}}}}},
 Queries: []declaration.Query{
 QUERY_DECLARATIONS
 {ID: "guard", Operation: "select", Table: declaration.Ref{Member: "metrics.member/v1", Symbol: "records"},
  Parameters: []declaration.Parameter{{ID: "scope", Type: "int64"}, {ID: "expected", Type: "int64"}},
  Predicate: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "scope"}, Value: declaration.Value{Kind: "int64", Set: true, Parameter: "scope"}},
  Projection: []declaration.Projection{{Aggregate: "count", Alias: "rows"}}, Results: []declaration.ResultField{{ID: "rows", Source: "rows", Type: "int64"}},
  Having: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "rows"}, Value: declaration.Value{Kind: "int64", Set: true, Parameter: "expected"}},
 },
 {ID: "begin", Operation: "insert", Table: declaration.Ref{Symbol: "receipts"}, Parameters: []declaration.Parameter{{ID: "id", Type: "int64"}},
  Assignments: []declaration.Assignment{{Column: "id", Value: declaration.Value{Kind: "int64", Set: true, Parameter: "id"}}}},
 {ID: "finish", Operation: "update", Table: declaration.Ref{Symbol: "receipts"}, Parameters: []declaration.Parameter{{ID: "id", Type: "int64"}, {ID: "observed", Type: "int64"}},
  Predicate: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Kind: "int64", Set: true, Parameter: "id"}},
  Assignments: []declaration.Assignment{{Column: "observed", Value: declaration.Value{Kind: "int64", Set: true, Parameter: "observed"}}},
  Returning: []declaration.Projection{{Column: "id"}, {Column: "observed"}}, Results: []declaration.ResultField{{ID: "id", Source: "id", Type: "int64"}, {ID: "observed", Source: "observed", Type: "int64"}}},
 {ID: "get", Method: "Get", Cardinality: "zero_or_one", Operation: "select", Table: declaration.Ref{Symbol: "receipts"},
  Parameters: []declaration.Parameter{{ID: "id", Type: "int64", GoField: "ID"}},
  Predicate: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Kind: "int64", Set: true, Parameter: "id"}},
  Projection: []declaration.Projection{{Column: "id"}, {Column: "observed"}}, Results: []declaration.ResultField{{ID: "id", Source: "id", Type: "int64", GoField: "ID"}, {ID: "observed", Source: "observed", Type: "int64", GoField: "Observed"}}},
 },
 Plans: []declaration.Plan{{ID: "write", Method: "Write", Parameters: []declaration.Parameter{{ID: "id", Type: "int64", GoField: "ID"}, {ID: "scope", Type: "int64", GoField: "Scope"}, {ID: "expected", Type: "int64", GoField: "Expected"}},
  Statements: []declaration.PlanStatement{
   {ID: "begin", Query: declaration.Ref{Symbol: "begin"}, Cardinality: "none", Affected: declaration.AffectedRows{Set: true, Min: 1, Max: 1}, Bindings: []declaration.PlanBinding{{Parameter: "id", FromParameter: "id"}}},
   {ID: "guard", Query: declaration.Ref{Symbol: "guard"}, Cardinality: "exactly_one", Bindings: []declaration.PlanBinding{{Parameter: "scope", FromParameter: "scope"}, {Parameter: "expected", FromParameter: "expected"}}},
   {ID: "finish", Query: declaration.Ref{Symbol: "finish"}, Cardinality: "exactly_one", Affected: declaration.AffectedRows{Set: true, Min: 1, Max: 1}, Bindings: []declaration.PlanBinding{{Parameter: "id", FromParameter: "id"}, {Parameter: "observed", FromStatement: "guard", FromResult: "rows"}}},
  }, Outputs: []declaration.PlanOutput{{Statement: "finish", Result: "id", GoField: "ID"}, {Statement: "finish", Result: "observed", GoField: "Observed"}},
 }},
}
//plystra:data metrics.member/v1
var Metrics = declaration.Member[declaration.NoAccess]{Namespace: "metrics",
 Tables: []declaration.Table{{ID: "records", Columns: []declaration.Column{{ID: "id", Type: "int64"}, {ID: "scope", Type: "int64"}, {ID: "score", Type: "int64", Nullable: true}, {ID: "amount", Type: "float64", Nullable: true}}}},
}
func init() { panic("declaration initialization must not execute") }
`
