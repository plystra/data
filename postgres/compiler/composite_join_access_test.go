package compiler_test

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/project"
	"github.com/plystra/data/protocol"
)

func TestGeneratedCompositeJoinBuildsFromSource(t *testing.T) {
	directory, analysis, response := analyzeCompositeJoin(t, "", "")
	joins := 0
	for _, root := range response.Output.Roots {
		for _, query := range root.Model.Queries {
			for _, join := range query.Joins {
				joins++
				if len(join.And) != 2 || join.And[0].Left.Column != "tenant" || join.And[1].Left.Column != "zone" {
					t.Fatal("source analysis lost ordered join equalities")
				}
			}
		}
	}
	if joins != 4 {
		t.Fatalf("join inventory = %d, want 4", joins)
	}
	request := compositeJoinEmitRequest(t, analysis, response)
	emitted := emitAggregateAccess(t, request)
	if repeated := emitAggregateAccess(t, request); !reflect.DeepEqual(emitted, repeated) {
		t.Fatal("composite join emission changed on repetition")
	}
	for _, artifact := range emitted.Output.Artifacts {
		if artifact.Query != nil && strings.Contains(string(artifact.Bytes), " JOIN ") {
			if !strings.Contains(string(artifact.Bytes), `AND "t0"."tenant" = "t1"."tenant" AND "t0"."zone" = "t1"."zone"`) {
				t.Fatal("emission lost composite ON intent")
			}
		}
	}
	writeAggregateArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")
}

func TestGeneratedCompositeJoinRejectsInvalidSource(t *testing.T) {
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{"wrong extra scalar", `Right: declaration.ColumnRef{Table: declaration.Ref{Member: "labels.member/v1", Symbol: "labels"}, Column: "tenant"}`, `Right: declaration.ColumnRef{Table: declaration.Ref{Member: "labels.member/v1", Symbol: "labels"}, Column: "id"}`, analyzer.CodeTypeCheck},
		{"missing extra column", `Column: "zone"}},`, `Column: "absent"}},`, analyzer.CodeUnresolvedReference},
		{"future left table", `Table: declaration.Ref{Symbol: "records"}, Column: "tenant"}, Right:`, `Table: declaration.Ref{Symbol: "future"}, Column: "tenant"}, Right:`, analyzer.CodeUnresolvedReference},
		{"wrong right table", `Right: declaration.ColumnRef{Table: declaration.Ref{Member: "labels.member/v1", Symbol: "labels"}, Column: "zone"}`, `Right: declaration.ColumnRef{Table: declaration.Ref{Symbol: "records"}, Column: "zone"}`, analyzer.CodeUnresolvedReference},
		{"wrong nullable row", `Label *string`, `Label string`, analyzer.CodeAccessContractMismatch},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, analysis, response := analyzeCompositeJoin(t, test.from, test.to)
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatal("invalid composite join source accepted")
			}
			found := false
			for _, diagnostic := range response.Diagnostics {
				found = found || diagnostic.Code == test.code
			}
			if !found {
				t.Fatalf("missing %s: %#v", test.code, response.Diagnostics)
			}
			assignments, resources := compositeJoinAssignments()
			request, err := project.PrepareEmitRequest("example.com/compositefixture", analysis, response, assignments, resources)
			var rejected *project.EmitAnalysisError
			if !errors.As(err, &rejected) || request.Schema != "" {
				t.Fatalf("invalid source reached emission: %s, %v", request.Schema, err)
			}
		})
	}
}

func analyzeCompositeJoin(t *testing.T, from, to string) (string, protocol.AnalyzeRequest, protocol.AnalyzeResponse) {
	t.Helper()
	source, err := os.ReadFile("testdata/composite-join/members.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	start := strings.Index(text, "Joins: []declaration.Join")
	end := strings.Index(text, "Parameters: []declaration.Parameter")
	if start < 0 || end < start {
		t.Fatal("composite join fixture has no reusable closed join")
	}
	join := text[start:end]
	queries := fmt.Sprintf(compositeJoinExtraQueries, strings.Replace(join, `Kind: "left"`, `Kind: "inner"`, 1), join, join)
	fixture := t.TempDir()
	writeAggregateFile(t, fixture, "members.go.txt", []byte(strings.Replace(text, "QUERY_DECLARATIONS", queries, 1)))
	contract, err := os.ReadFile("testdata/composite-join/contract.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	writeAggregateFile(t, fixture, "contract.go.txt", contract)
	return analyzeQuerySourceFixture(t, fixture, "composite-join", "example.com/compositefixture", from, to)
}

func compositeJoinAssignments() ([]project.Assignment, project.ConfiguredResources) {
	return []project.Assignment{
			{MemberID: "records.member/v1", Resource: "database.primary", Access: "access.records"},
			{MemberID: "labels.member/v1", Resource: "database.primary"},
		}, project.ConfiguredResources{ModulePath: "example.com/compositefixture", Instances: []project.ConfiguredResource{
			{Name: "access.records", Provider: "example.com/compositefixture/dataaccess.New", SourcePath: "plystra.yaml", SourceLine: 3, SourceColumn: 7},
			{Name: "database.primary", Provider: "github.com/plystra/data/postgres.New", SourcePath: "plystra.yaml", SourceLine: 5, SourceColumn: 7, ProviderVisible: true, ResourceID: "data.database/v1"},
		}}
}

func compositeJoinEmitRequest(t *testing.T, analysis protocol.AnalyzeRequest, response protocol.AnalyzeResponse) protocol.EmitRequest {
	t.Helper()
	assignments, resources := compositeJoinAssignments()
	request, err := project.PrepareEmitRequest("example.com/compositefixture", analysis, response, assignments, resources)
	if err != nil {
		t.Fatal(err)
	}
	return request
}

const compositeJoinExtraQueries = `
{ID: "matched", Method: "Matched", Cardinality: "many", Operation: "select", Table: declaration.Ref{Symbol: "records"}, %s
 Parameters: []declaration.Parameter{{ID: "tenant", Type: "string", GoField: "Tenant"}},
 Predicate: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "tenant"}, Value: declaration.Value{Kind: "string", Set: true, Parameter: "tenant"}},
 Projection: []declaration.Projection{{Column: "id"}, {Table: declaration.Ref{Member: "labels.member/v1", Symbol: "labels"}, Column: "label"}},
 Results: []declaration.ResultField{{ID: "id", Source: "id", Type: "int64", GoField: "ID"}, {ID: "label", Source: "label", Type: "string", GoField: "Label"}},
 Ordering: []declaration.Ordering{{Column: "id", Direction: "asc"}},
},
{ID: "summary", Method: "Summary", Cardinality: "exactly_one", Operation: "select", Table: declaration.Ref{Symbol: "records"}, %s
 Parameters: []declaration.Parameter{{ID: "tenant", Type: "string", GoField: "Tenant"}},
 Predicate: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "tenant"}, Value: declaration.Value{Kind: "string", Set: true, Parameter: "tenant"}},
 Projection: []declaration.Projection{{Aggregate: "count", Alias: "rows"}, {Aggregate: "count", Table: declaration.Ref{Member: "labels.member/v1", Symbol: "labels"}, Column: "id", Alias: "matched"}},
 Results: []declaration.ResultField{{ID: "rows", Source: "rows", Type: "int64", GoField: "Rows"}, {ID: "matched", Source: "matched", Type: "int64", GoField: "Matched"}},
},
{ID: "guard", Operation: "select", Table: declaration.Ref{Symbol: "records"}, %s
 Parameters: []declaration.Parameter{{ID: "tenant", Type: "string"}, {ID: "id", Type: "int64"}},
 Predicate: declaration.Predicate{Kind: "and", Items: []declaration.Predicate{
  {Kind: "equal", Left: declaration.ColumnRef{Column: "tenant"}, Value: declaration.Value{Kind: "string", Set: true, Parameter: "tenant"}},
  {Kind: "equal", Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Kind: "int64", Set: true, Parameter: "id"}},
  {Kind: "is-not-null", Left: declaration.ColumnRef{Table: declaration.Ref{Member: "labels.member/v1", Symbol: "labels"}, Column: "label"}},
 }}, Projection: []declaration.Projection{{Table: declaration.Ref{Member: "labels.member/v1", Symbol: "labels"}, Column: "label"}},
 Results: []declaration.ResultField{{ID: "label", Source: "label", Type: "string", Nullable: true}},
},
`
