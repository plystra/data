package compiler_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/project"
	"github.com/plystra/data/protocol"
)

func TestGeneratedParameterOffsetBuildsFromSource(t *testing.T) {
	directory, analysis, response := analyzeParameterOffset(t, "", "")
	request := parameterOffsetEmitRequest(t, analysis, response)
	emitted := emitAggregateAccess(t, request)
	if repeated := emitAggregateAccess(t, request); !reflect.DeepEqual(emitted, repeated) {
		t.Fatal("offset emission changed on repetition")
	}
	found := 0
	for _, artifact := range emitted.Output.Artifacts {
		if artifact.Query == nil || artifact.Query.OffsetParameter == "" {
			continue
		}
		found++
		want := " OFFSET $1;"
		if artifact.Query.ID == "list" {
			want = " OFFSET $2;"
		}
		limit := ""
		if artifact.Query.ID == "window" || artifact.Query.ID == "distinct" {
			want, limit = " LIMIT $1 OFFSET $2;", "size"
		}
		if artifact.Query.OffsetParameter != "skip" || artifact.Query.LimitParameter != limit || !strings.Contains(string(artifact.Bytes), want) {
			t.Fatalf("lost offset metadata or SQL: %#v, %s", artifact.Query, artifact.Bytes)
		}
	}
	if found != 4 {
		t.Fatalf("offset query artifacts = %d, want 4", found)
	}
	writeAggregateArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")
}

func TestGeneratedParameterOffsetRejectsInvalidSource(t *testing.T) {
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{"missing parameter", `OffsetParameter: "skip"`, `OffsetParameter: "missing"`, analyzer.CodeInvalidRootShape},
		{"mixed literal", `OffsetParameter: "skip"`, `HasOffset: true, OffsetParameter: "skip"`, analyzer.CodeInvalidRootShape},
		{"wrong field shape", `OffsetParameter: "skip"`, `OffsetParameter: true`, analyzer.CodeTypeCheck},
		{"unordered group", `Ordering: []declaration.Ordering{{Column: "category", Direction: "asc"}}`, `Ordering: []declaration.Ordering{}`, analyzer.CodeInvalidRootShape},
		{"negative literal binding", `Int64: 2`, `Int64: -1`, analyzer.CodeInvalidRootShape},
		{"wrong request scalar", `Skip int64`, `Skip uint64`, analyzer.CodeAccessContractMismatch},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, analysis, response := analyzeParameterOffset(t, test.from, test.to)
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatal("invalid offset source accepted")
			}
			found := false
			for _, diagnostic := range response.Diagnostics {
				found = found || diagnostic.Code == test.code
			}
			if !found {
				t.Fatalf("missing %s diagnostic: %#v", test.code, response.Diagnostics)
			}
			assignments, resources := parameterOffsetAssignments()
			request, err := project.PrepareEmitRequest("example.com/offsetfixture", analysis, response, assignments, resources)
			var rejected *project.EmitAnalysisError
			if !errors.As(err, &rejected) || request.Schema != "" {
				t.Fatalf("invalid offset reached emission: %s, %v", request.Schema, err)
			}
		})
	}
}

func analyzeParameterOffset(t *testing.T, from, to string) (string, protocol.AnalyzeRequest, protocol.AnalyzeResponse) {
	t.Helper()
	fixture := t.TempDir()
	for _, name := range []string{"contract.go.txt", "members.go.txt"} {
		source, err := os.ReadFile(filepath.Join("testdata", "limit-parameter", name))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.NewReplacer("limitfixture", "offsetfixture", "LimitParameter", "OffsetParameter", "LimitRequest", "OffsetRequest", "PageSize", "Skip", "page-size", "skip").Replace(string(source))
		if name == "contract.go.txt" {
			text = strings.Replace(text, "type Resource interface {", "type Resource interface {\n Window(context.Context, Window) ([]Row, error)\n Distinct(context.Context, Window) ([]Category, error)", 1)
			text += "\ntype Window struct { Size int64; Skip int64 }\ntype Category struct { Category string }\n"
		} else {
			text = strings.Replace(text, "Queries: []declaration.Query{", "Queries: []declaration.Query{"+offsetWindowQueries, 1)
		}
		writeAggregateFile(t, fixture, name, []byte(text))
	}
	return analyzeQuerySourceFixture(t, fixture, "parameter-offset", "example.com/offsetfixture", from, to)
}

const offsetWindowQueries = `
 {ID: "window", Method: "Window", Cardinality: "many", Operation: "select",
  Table: declaration.Ref{Member: "catalog.member/v1", Symbol: "records"},
  Joins: []declaration.Join{{Kind: "left", Table: declaration.Ref{Symbol: "writes"}, On: declaration.JoinCondition{
   Left: declaration.ColumnRef{Table: declaration.Ref{Member: "catalog.member/v1", Symbol: "records"}, Column: "id"}, Right: declaration.ColumnRef{Table: declaration.Ref{Symbol: "writes"}, Column: "id"},
  }}},
  Parameters: []declaration.Parameter{{ID: "size", GoField: "Size", Type: "int64"}, {ID: "skip", GoField: "Skip", Type: "int64"}},
  Projection: []declaration.Projection{{Column: "id"}, {Column: "category"}},
  Results: []declaration.ResultField{{ID: "id", Source: "id", GoField: "ID", Type: "int64"}, {ID: "category", Source: "category", GoField: "Category", Type: "string"}},
  Ordering: []declaration.Ordering{{Column: "id", Direction: "asc"}}, LimitParameter: "size", OffsetParameter: "skip",
 },
 {ID: "distinct", Method: "Distinct", Cardinality: "many", Operation: "select", Distinct: true,
  Table: declaration.Ref{Member: "catalog.member/v1", Symbol: "records"},
  Parameters: []declaration.Parameter{{ID: "size", GoField: "Size", Type: "int64"}, {ID: "skip", GoField: "Skip", Type: "int64"}},
  Projection: []declaration.Projection{{Column: "category"}},
  Results: []declaration.ResultField{{ID: "category", Source: "category", GoField: "Category", Type: "string"}},
  Ordering: []declaration.Ordering{{Column: "category", Direction: "asc"}}, LimitParameter: "size", OffsetParameter: "skip",
 },
`

func parameterOffsetAssignments() ([]project.Assignment, project.ConfiguredResources) {
	assignments, resources := parameterLimitAssignments()
	resources.ModulePath = "example.com/offsetfixture"
	resources.Instances[0].Provider = "example.com/offsetfixture/dataaccess.New"
	return assignments, resources
}

func parameterOffsetEmitRequest(t *testing.T, analysis protocol.AnalyzeRequest, response protocol.AnalyzeResponse) protocol.EmitRequest {
	t.Helper()
	assignments, resources := parameterOffsetAssignments()
	request, err := project.PrepareEmitRequest("example.com/offsetfixture", analysis, response, assignments, resources)
	if err != nil {
		t.Fatal(err)
	}
	return request
}
