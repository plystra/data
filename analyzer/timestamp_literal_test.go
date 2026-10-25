package analyzer_test

import (
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/declaration"
)

const timestampLiteralText = "2026-10-25T12:34:56.123456789+09:00"

func timestampLiteralSource() string {
	body := strings.ReplaceAll(uuidLiteralSource, "declaration.TypeUUID", `"timestamp"`)
	return strings.ReplaceAll(body, "01234567-89AB-CDEF-0123-456789ABCDEF", timestampLiteralText)
}

func timestampLiteralSnapshot(t *testing.T, body string) analyzer.Snapshot {
	t.Helper()
	snapshot := uuidLiteralSnapshot(body)
	contract := string(snapshot.Packages[1].Files[0].Content)
	contract = strings.Replace(contract, `import "context"`, `import ("context"; "time")`, 1)
	snapshot.Packages[1].Files[0].Content = []byte(strings.ReplaceAll(contract, "[16]byte", "time.Time"))
	snapshot.StandardExports = timestampStandardExports(t)
	return snapshot
}

func TestAnalyzeTimestampLiterals(t *testing.T) {
	body := timestampLiteralSource()
	snapshot := timestampLiteralSnapshot(t, body)
	result, err := analyzer.Analyze(snapshot)
	if err != nil || !result.Valid || len(result.Roots) != 1 {
		t.Fatalf("timestamp literal source: %v, %v", err, result.Diagnostics)
	}
	model := result.Roots[0].Model
	want := declaration.Timestamp(timestampLiteralText)
	if model.Tables[0].Columns[0].Default != want || model.Tables[0].Constraints[0].Check.Value != want || model.Queries[0].Predicate.Value != want || len(result.Roots[0].QueryMethods) != 1 {
		t.Fatal("timestamp constant or typed access mapping lost")
	}
	for _, text := range []string{"now", "infinity", "2026-10-25", "2026-02-29T12:00:00Z"} {
		snapshot.Packages[2].Files[0].Content = []byte(strings.ReplaceAll(body, timestampLiteralText, text))
		result, err := analyzer.Analyze(snapshot)
		if err != nil || result.Valid || len(result.Diagnostics) == 0 {
			t.Fatalf("invalid timestamp source accepted: %v, %v", err, result.Diagnostics)
		}
	}
	body = strings.Replace(body, `Default: declaration.Value{Kind: "timestamp", Set: true, String: identity}`, "Default: declaration.Timestamp(identity)", 1)
	snapshot.Packages[2].Files[0].Content = []byte(body)
	snapshot.Packages[0].Files[0].Content = append(snapshot.Packages[0].Files[0].Content, []byte("\nfunc Timestamp(value string) Value { panic(\"must never execute\") }\n")...)
	result, err = analyzer.Analyze(snapshot)
	if err != nil || result.Valid || !hasCode(result, analyzer.CodeUnsupportedExpression) {
		t.Fatalf("timestamp helper call changed authored grammar: %v, %v", err, result.Diagnostics)
	}
}

func TestTimestampLiteralCompilerCommandAnalyzeAndEmit(t *testing.T) {
	body := timestampLiteralSource()
	invalid := strings.ReplaceAll(body, timestampLiteralText, "now")
	checkLiteralCompilerCommand(t, []analyzer.Snapshot{timestampLiteralSnapshot(t, body), timestampLiteralSnapshot(t, invalid)}, "'2026-10-25T03:34:56.123456Z'::timestamptz", "Timestamp")
}
