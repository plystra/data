package analyzer_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
)

func TestAnalyzeTimestampAccessFields(t *testing.T) {
	const body = `package model
import (
 "github.com/plystra/data/database"
 "github.com/plystra/data/declaration"
)
//plystra:data accounts.reader/v1
var Reader = declaration.Member[database.Resource]{
 Namespace: "accounts",
 Tables: []declaration.Table{{ID: "users", Columns: []declaration.Column{{ID: "occurred", Type: "timestamp"}, {ID: "optional", Type: "timestamp", Nullable: true}}}},
 Queries: []declaration.Query{{ID: "read", Method: "Read", Cardinality: "exactly_one", Operation: "select", Table: declaration.Ref{Symbol: "users"},
  Parameters: []declaration.Parameter{{ID: "occurred", GoField: "Occurred", Type: "timestamp"}},
  Predicate: declaration.Predicate{Kind: "equal", Left: declaration.ColumnRef{Column: "occurred"}, Value: declaration.Value{Kind: "timestamp", Set: true, Parameter: "occurred"}},
  Projection: []declaration.Projection{{Column: "occurred"}, {Column: "optional"}},
  Results: []declaration.ResultField{{ID: "occurred", GoField: "Occurred", Source: "occurred", Type: "timestamp"}, {ID: "optional", GoField: "Optional", Source: "optional", Type: "timestamp", Nullable: true}},
 }},
}`
	const contract = "package database\nimport (\"context\"; \"time\")\ntype Request struct{ Occurred time.Time }\ntype Row struct{ Occurred time.Time; Optional *time.Time }\ntype Resource interface{ Read(context.Context, Request) (Row, error) }\n"
	exports := timestampStandardExports(t)
	for _, test := range []struct {
		name, contract string
		valid          bool
	}{
		{"timestamp", contract, true},
		{"alias", strings.ReplaceAll(contract, "Occurred time.Time", "Occurred Stamp") + "\ntype Stamp = time.Time\n", true},
		{"string request", strings.Replace(contract, "Request struct{ Occurred time.Time", "Request struct{ Occurred string", 1), false},
		{"named wrapper", strings.Replace(contract, "Row struct{ Occurred time.Time", "Row struct{ Occurred Stamp", 1) + "\ntype Stamp time.Time\n", false},
		{"non-null result", strings.Replace(contract, "Optional *time.Time", "Optional time.Time", 1), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			snapshot := sourceSnapshot(body, analyzer.ResourceContract{ImportPath: "github.com/plystra/data/database", TypeName: "Resource", ID: resourceID})
			snapshot.Packages[1].Files[0].Content = []byte(test.contract)
			snapshot.StandardExports = exports
			result, err := analyzer.Analyze(snapshot)
			if err != nil || result.Valid != test.valid || (!test.valid && !hasCode(result, analyzer.CodeAccessContractMismatch)) {
				t.Fatalf("timestamp access mapping = %#v, %v", result, err)
			}
		})
	}
}

func timestampStandardExports(t *testing.T) []analyzer.StandardExport {
	t.Helper()
	command := exec.Command("go", "list", "-deps", "-export", "-f", "{{if .Export}}{{.ImportPath}}|{{.Export}}{{end}}", "time")
	command.Env = append(os.Environ(), "GOWORK=off")
	output, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	var exports []analyzer.StandardExport
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		importPath, name, ok := strings.Cut(strings.TrimSpace(line), "|")
		if !ok {
			t.Fatalf("invalid standard export listing %q", line)
		}
		content, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		exports = append(exports, analyzer.StandardExport{ImportPath: importPath, Content: content})
	}
	return exports
}
