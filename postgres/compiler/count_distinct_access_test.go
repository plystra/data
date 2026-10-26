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

func TestGeneratedCountDistinctBuildsFromSource(t *testing.T) {
	directory, analysis, response := analyzeCountDistinct(t, "", "")
	request := countDistinctEmitRequest(t, analysis, response)
	emitted := emitAggregateAccess(t, request)
	if repeated := emitAggregateAccess(t, request); !reflect.DeepEqual(emitted, repeated) {
		t.Fatal("COUNT DISTINCT artifacts changed on repetition")
	}
	queries := 0
	for _, artifact := range emitted.Output.Artifacts {
		if artifact.Query == nil {
			continue
		}
		for _, projection := range artifact.Query.Projection {
			if projection.Distinct {
				queries++
				if !strings.Contains(string(artifact.Bytes), "COUNT(DISTINCT ") {
					t.Fatal("COUNT DISTINCT metadata lost SQL intent")
				}
				break
			}
		}
		if artifact.Query.ID == "groups" && !strings.Contains(string(artifact.Bytes), `HAVING COUNT(DISTINCT "id") >= $1 ORDER BY COUNT(DISTINCT "id") DESC, "records"."scope" ASC LIMIT $2 OFFSET $3;`) {
			t.Fatalf("COUNT DISTINCT grouping lost expressions: %s", artifact.Bytes)
		}
	}
	if queries != 5 {
		t.Fatalf("COUNT DISTINCT query inventory = %d, want 5", queries)
	}
	writeAggregateArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")
}

func TestGeneratedCountDistinctRejectsInvalidSource(t *testing.T) {
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{"star", `Distinct: true, Column: "id"`, `Distinct: true`, analyzer.CodeInvalidRootShape},
		{"ordinary", `Aggregate: "count", Distinct: true, Column: "id"`, `Distinct: true, Column: "id"`, analyzer.CodeInvalidRootShape},
		{"invalid bool", `Distinct: true`, `Distinct: "true"`, analyzer.CodeTypeCheck},
		{"missing imported column", `Distinct: true, Column: "id"`, `Distinct: true, Column: "missing"`, analyzer.CodeUnresolvedReference},
		{"wrong row field", `Unique int64`, `Unique uint64`, analyzer.CodeAccessContractMismatch},
		{"nullable row field", `Unique int64`, `Unique *int64`, analyzer.CodeAccessContractMismatch},
		{"wrong HAVING parameter", `ID: "expected", Type: "int64"`, `ID: "expected", Type: "string"`, analyzer.CodeUnresolvedReference},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, analysis, response := analyzeCountDistinct(t, test.from, test.to)
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatal("invalid COUNT DISTINCT source accepted")
			}
			matched := false
			for _, diagnostic := range response.Diagnostics {
				matched = matched || diagnostic.Code == test.code
			}
			if !matched {
				t.Fatalf("missing %s: %#v", test.code, response.Diagnostics)
			}
			assignments, resources := countDistinctAssignments()
			request, err := project.PrepareEmitRequest("example.com/countdistinctfixture", analysis, response, assignments, resources)
			var rejected *project.EmitAnalysisError
			if !errors.As(err, &rejected) || request.Schema != "" {
				t.Fatalf("invalid COUNT DISTINCT source reached emission: %s, %v", request.Schema, err)
			}
		})
	}
}

func analyzeCountDistinct(t *testing.T, from, to string) (string, protocol.AnalyzeRequest, protocol.AnalyzeResponse) {
	t.Helper()
	fixture := t.TempDir()
	var queries strings.Builder
	for _, method := range []struct{ name, cardinality string }{{"Required", "exactly_one"}, {"Optional", "zero_or_one"}, {"Many", "many"}} {
		fmt.Fprintf(&queries, countDistinctQuery, strings.ToLower(method.name), method.name, method.cardinality)
	}
	for _, name := range []string{"contract.go.txt", "members.go.txt"} {
		source, err := os.ReadFile(filepath.Join("testdata", "count-distinct", name))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Replace(string(source), "QUERY_DECLARATIONS", queries.String(), 1)
		writeAggregateFile(t, fixture, name, []byte(text))
	}
	return analyzeQuerySourceFixture(t, fixture, "count-distinct", "example.com/countdistinctfixture", from, to)
}

func countDistinctAssignments() ([]project.Assignment, project.ConfiguredResources) {
	assignments, resources := ungroupedHavingAssignments()
	assignments[1].MemberID = "catalog.member/v1"
	resources.ModulePath = "example.com/countdistinctfixture"
	resources.Instances[0].Provider = "example.com/countdistinctfixture/dataaccess.New"
	return assignments, resources
}

func countDistinctEmitRequest(t *testing.T, analysis protocol.AnalyzeRequest, response protocol.AnalyzeResponse) protocol.EmitRequest {
	t.Helper()
	assignments, resources := countDistinctAssignments()
	request, err := project.PrepareEmitRequest("example.com/countdistinctfixture", analysis, response, assignments, resources)
	if err != nil {
		t.Fatal(err)
	}
	return request
}

const countDistinctQuery = `{ID: "%s", Method: "%s", Cardinality: "%s", Operation: "select", Table: declaration.Ref{Symbol: "scopes"},
 Joins: []declaration.Join{{Kind: "left", Table: declaration.Ref{Member: "catalog.member/v1", Symbol: "records"}, On: declaration.JoinCondition{
  Left: declaration.ColumnRef{Table: declaration.Ref{Symbol: "scopes"}, Column: "id"}, Right: declaration.ColumnRef{Table: declaration.Ref{Member: "catalog.member/v1", Symbol: "records"}, Column: "scope"}}}},
 Parameters: []declaration.Parameter{{ID: "scope", Type: "int64", GoField: "Scope"}, {ID: "expected", Type: "int64", GoField: "Expected"}},
 Predicate: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Kind: "int64", Set: true, Parameter: "scope"}},
 Projection: []declaration.Projection{
  {Aggregate: "count", Alias: "rows"},
  {Aggregate: "count", Table: declaration.Ref{Member: "catalog.member/v1", Symbol: "records"}, Column: "id", Alias: "matched"},
  {Aggregate: "count", Distinct: true, Table: declaration.Ref{Member: "catalog.member/v1", Symbol: "records"}, Column: "id", Alias: "unique"},
  {Aggregate: "count", Distinct: true, Table: declaration.Ref{Member: "catalog.member/v1", Symbol: "records"}, Column: "label", Alias: "labels"}},
 Results: []declaration.ResultField{{ID: "rows", Source: "rows", Type: "int64", GoField: "Rows"}, {ID: "matched", Source: "matched", Type: "int64", GoField: "Matched"},
  {ID: "unique", Source: "unique", Type: "int64", GoField: "Unique"}, {ID: "labels", Source: "labels", Type: "int64", GoField: "Labels"}},
 Having: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "unique"}, Value: declaration.Value{Kind: "int64", Set: true, Parameter: "expected"}},
},
`
