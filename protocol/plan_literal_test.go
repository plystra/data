package protocol_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/database"
	"github.com/plystra/data/declaration"
	postgres "github.com/plystra/data/postgres/compiler"
	"github.com/plystra/data/protocol"
)

func literalPlanEmitRequest(t *testing.T, value declaration.Value) protocol.EmitRequest {
	t.Helper()
	request := validEmitRequest(t)
	request.Analyze.Roots[0].Model = normalized(t, declaration.Member[struct{}]{Namespace: "literals",
		Tables: []declaration.Table{{ID: "records", Columns: []declaration.Column{{ID: "value", Type: value.Kind}}}},
		Queries: []declaration.Query{{ID: "read", Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: "records"}, Parameters: []declaration.Parameter{{ID: "value", Type: value.Kind}},
			Projection: []declaration.Projection{{Column: "value"}}, Results: []declaration.ResultField{{ID: "value", Source: "value", Type: value.Kind}},
			Predicate: declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "value"}, Value: declaration.Value{Set: true, Kind: value.Kind, Parameter: "value"}},
		}},
		Plans: []declaration.Plan{{ID: "read-plan", Statements: []declaration.PlanStatement{{ID: "read", Query: declaration.Ref{Symbol: "read"}, Cardinality: declaration.CardinalityMany, Bindings: []declaration.PlanBinding{{Parameter: "value", Value: value}}}}}},
	})
	request.Analyze.Digest, _ = analyzer.ResultDigest(request.Analyze.Roots, nil, false)
	request.AnalyzeDigest = request.Analyze.Digest
	refreshEmitDigest(t, &request)
	return request
}

func TestEmitAtomicPlanLiteralFrame(t *testing.T) {
	for _, test := range []struct {
		value declaration.Value
		want  database.Argument
	}{
		{declaration.Bool(false), database.BoolArgument(false)},
		{declaration.Bytes("0027ff"), database.BytesArgument([]byte{0, '\'', 255})},
		{declaration.Float64(-1.25), database.Float64Argument(-1.25)},
		{declaration.Int64(-17), database.Int64Argument(-17)},
		{declaration.Uint64(^uint64(0)), database.Uint64Argument(^uint64(0))},
		{declaration.String("'\\\""), database.StringArgument("'\\\"")},
		{declaration.UUID("00112233-4455-6677-8899-AABBCCDDEEFF"), database.UUIDArgument([16]byte{0, 17, 34, 51, 68, 85, 102, 119, 136, 153, 170, 187, 204, 221, 238, 255})},
		{declaration.Timestamp("2026-10-26T09:08:07.123456789+09:00"), database.TimestampArgument(time.Date(2026, 10, 26, 0, 8, 7, 123456000, time.UTC))},
		{declaration.Timestamp("0000-01-01T00:00:00+01:00"), database.TimestampArgument(time.Date(0, 1, 1, 0, 0, 0, 0, time.FixedZone("", 3600)))},
		{declaration.Timestamp("9999-12-31T23:59:59-01:00"), database.TimestampArgument(time.Date(9999, 12, 31, 23, 59, 59, 0, time.FixedZone("", -3600)))},
		{declaration.Bytes(""), database.BytesArgument(nil)}, {declaration.String(""), database.StringArgument("")},
		{declaration.Float64(0), database.Float64Argument(0)}, {declaration.Int64(0), database.Int64Argument(0)}, {declaration.Uint64(0), database.Uint64Argument(0)},
	} {
		t.Run(string(test.value.Kind), func(t *testing.T) {
			request := literalPlanEmitRequest(t, test.value)
			var input, output bytes.Buffer
			if err := protocol.WriteFrame(&input, request); err != nil {
				t.Fatal(err)
			}
			if err := protocol.Run(&input, &output); err != nil {
				t.Fatal(err)
			}
			var response protocol.EmitResponse
			if err := protocol.ReadFrame(&output, &response); err != nil || response.Status != protocol.StatusSucceeded || output.Len() != 0 {
				t.Fatalf("literal emission: %v, %v", response.Diagnostics, err)
			}
			if err := protocol.ValidateEmitResponse(request, response); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, artifact := range response.Output.Artifacts {
				if artifact.Plan == nil {
					continue
				}
				found = true
				if len(artifact.Plan.Parameters) != 0 || !reflect.DeepEqual(artifact.Plan.Statements[0].Args, []database.Argument{test.want}) {
					t.Fatalf("literal changed or gained request inputs: %#v", artifact.Plan)
				}
			}
			if !found {
				t.Fatal("missing literal plan artifact")
			}
		})
	}
}

func TestEmitAtomicPlanLiteralMetadataTamper(t *testing.T) {
	request := literalPlanEmitRequest(t, declaration.Int64(17))
	response := protocol.HandleEmit(request)
	if response.Status != protocol.StatusSucceeded {
		t.Fatal(response.Diagnostics)
	}
	replacement := protocol.HandleEmit(literalPlanEmitRequest(t, declaration.Int64(18)))
	if replacement.Status != protocol.StatusSucceeded {
		t.Fatal(replacement.Diagnostics)
	}
	var replacementPlan protocol.StagedArtifact
	for _, artifact := range replacement.Output.Artifacts {
		if artifact.Plan != nil {
			replacementPlan = artifact
		}
	}
	if replacementPlan.Plan == nil {
		t.Fatal("missing replacement plan")
	}
	var path, digest string
	var changed *protocol.PlanMetadata
	for i := range response.Output.Artifacts {
		artifact := &response.Output.Artifacts[i]
		if artifact.Plan == nil {
			continue
		}
		artifact.Plan, artifact.Bytes, artifact.Digest = replacementPlan.Plan, replacementPlan.Bytes, replacementPlan.Digest
		path, digest, changed = artifact.Path, artifact.Digest, artifact.Plan
	}
	if path == "" {
		t.Fatal("missing plan artifact")
	}
	for i := range response.Output.Artifacts {
		artifact := &response.Output.Artifacts[i]
		if !strings.HasSuffix(artifact.Path, "/manifest.json") {
			continue
		}
		var manifest map[string]json.RawMessage
		if err := json.Unmarshal(artifact.Bytes, &manifest); err != nil {
			t.Fatal(err)
		}
		var entries []map[string]json.RawMessage
		if err := json.Unmarshal(manifest["artifacts"], &entries); err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			var entryPath string
			if err := json.Unmarshal(entry["path"], &entryPath); err != nil {
				t.Fatal(err)
			}
			if entryPath == path {
				entry["digest"], _ = json.Marshal(digest)
				entry["plan"], _ = json.Marshal(changed)
			}
		}
		manifest["artifacts"], _ = json.Marshal(entries)
		artifact.Bytes, _ = json.Marshal(manifest)
		artifact.Digest = postgres.DigestSQL(string(artifact.Bytes))
	}
	refreshEmitOutputDigest(t, &response)
	if err := protocol.ValidateEmitResponse(request, response); err == nil {
		t.Fatal("self-consistent literal metadata tamper accepted")
	}
}

func TestEmitAtomicPlanLiteralRejections(t *testing.T) {
	for _, edit := range []func(*declaration.PlanBinding){
		func(b *declaration.PlanBinding) { b.FromParameter = "input" },
		func(b *declaration.PlanBinding) { b.FromStatement, b.FromResult = "earlier", "value" },
		func(b *declaration.PlanBinding) { b.FromResult = "value" },
		func(b *declaration.PlanBinding) { b.Value.Set = false },
		func(b *declaration.PlanBinding) { b.Value.Parameter = "input" },
		func(b *declaration.PlanBinding) { b.Value = declaration.Bool(false) },
	} {
		request := literalPlanEmitRequest(t, declaration.Int64(17))
		edit(&request.Analyze.Roots[0].Model.Plans[0].Statements[0].Bindings[0])
		request.Analyze.Digest, _ = analyzer.ResultDigest(request.Analyze.Roots, nil, false)
		request.AnalyzeDigest = request.Analyze.Digest
		refreshEmitDigest(t, &request)
		response := protocol.HandleEmit(request)
		if response.Status != protocol.StatusRejected || len(response.Output.Artifacts) != 0 || response.OutputDigest != "" || len(response.Diagnostics) != 1 || response.Diagnostics[0].Code != analyzer.CodeEmitInput {
			t.Fatalf("invalid literal emitted artifacts: %#v", response)
		}
		if err := protocol.ValidateEmitResponse(request, response); err != nil {
			t.Fatal(err)
		}
	}
}
