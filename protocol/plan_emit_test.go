package protocol_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/database"
	"github.com/plystra/data/declaration"
	postgres "github.com/plystra/data/postgres/compiler"
	"github.com/plystra/data/protocol"
)

func TestEmitBindsAtomicPlanInputsResultsAndMutationAssertions(t *testing.T) {
	request := validEmitRequest(t)
	model := request.Analyze.Roots[0].Model
	model.Queries = []declaration.Query{
		{ID: "read", Operation: declaration.OperationSelect, Table: declaration.Ref{Symbol: "accounts"},
			Parameters: []declaration.Parameter{{ID: "id", Type: declaration.TypeInt64}},
			Projection: []declaration.Projection{{Column: "id"}}, Results: []declaration.ResultField{{ID: "id", Source: "id", Type: declaration.TypeInt64}},
			Predicate: declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Set: true, Kind: declaration.TypeInt64, Parameter: "id"}}},
		{ID: "remove", Operation: declaration.OperationDelete, Table: declaration.Ref{Symbol: "accounts"},
			Parameters: []declaration.Parameter{{ID: "id", Type: declaration.TypeInt64}},
			Predicate:  declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Set: true, Kind: declaration.TypeInt64, Parameter: "id"}}},
	}
	model.Plans = []declaration.Plan{{ID: "remove-plan", Parameters: []declaration.Parameter{{ID: "account-id", Type: declaration.TypeInt64}}, Statements: []declaration.PlanStatement{
		{ID: "read", Query: declaration.Ref{Symbol: "read"}, Cardinality: declaration.CardinalityExactlyOne, Bindings: []declaration.PlanBinding{{Parameter: "id", FromParameter: "account-id"}}},
		{ID: "remove", Query: declaration.Ref{Symbol: "remove"}, Cardinality: declaration.CardinalityNone, Affected: declaration.AffectedRows{Set: true, Min: 1, Max: 1}, Bindings: []declaration.PlanBinding{{Parameter: "id", FromStatement: "read", FromResult: "id"}}},
	}}}
	request.Analyze.Roots[0].Model = normalized(t, declaration.Member[struct{}]{Namespace: model.Namespace, Tables: model.Tables, Queries: model.Queries, Plans: model.Plans, Migrations: model.Migrations})
	request.Analyze.Digest, _ = analyzer.ResultDigest(request.Analyze.Roots, nil, false)
	request.AnalyzeDigest = request.Analyze.Digest
	refreshEmitDigest(t, &request)
	base := protocol.HandleEmit(request)
	if base.Status != protocol.StatusSucceeded {
		t.Fatalf("emit = %#v", base.Diagnostics)
	}
	if err := protocol.ValidateEmitResponse(request, base); err != nil {
		t.Fatal(err)
	}
	var metadata *protocol.PlanMetadata
	for _, artifact := range base.Output.Artifacts {
		if artifact.Plan != nil {
			metadata = artifact.Plan
		}
	}
	if metadata == nil || len(metadata.Parameters) != 1 || metadata.Parameters[0].ID != "account-id" || len(metadata.Statements) != 2 {
		t.Fatalf("plan metadata = %#v", metadata)
	}
	if metadata.Statements[0].Args[0].FromInput.ID != "account-id" || metadata.Statements[1].Args[0].FromResult.Statement != "read" || metadata.Statements[1].Affected != database.ExactAffectedRows(1) || metadata.Statements[1].ReturnsRows {
		t.Fatal("staged plan lost execution bindings or assertions")
	}
	for _, edit := range []func(*protocol.PlanMetadata){
		func(plan *protocol.PlanMetadata) { plan.Parameters[0].ID = "other-id" },
		func(plan *protocol.PlanMetadata) { plan.Statements[0].Args[0].FromInput.ID = "other-id" },
		func(plan *protocol.PlanMetadata) { plan.Statements[1].Args[0].FromResult.Column = 1 },
		func(plan *protocol.PlanMetadata) { plan.Statements[1].Affected.Min = 0 },
		func(plan *protocol.PlanMetadata) { plan.Statements[1].ReturnsRows = true },
	} {
		payload, err := json.Marshal(base)
		if err != nil {
			t.Fatal(err)
		}
		var response protocol.EmitResponse
		if err := json.Unmarshal(payload, &response); err != nil {
			t.Fatal(err)
		}
		for index := range response.Output.Artifacts {
			artifact := &response.Output.Artifacts[index]
			if artifact.Plan == nil {
				continue
			}
			edit(artifact.Plan)
			artifact.Bytes, err = json.Marshal(artifact.Plan)
			if err != nil {
				t.Fatal(err)
			}
			artifact.Digest = postgres.DigestSQL(string(artifact.Bytes))
		}
		refreshEmitOutputDigest(t, &response)
		if err := protocol.ValidateEmitResponse(request, response); err == nil {
			t.Fatal("rehashing changed plan bindings or assertions bypassed accepted intent")
		}
	}
}

func TestEmitValidatesCompletePlanArtifactJSON(t *testing.T) {
	request := literalPlanEmitRequest(t, declaration.Timestamp("0000-01-01T00:00:00+01:00"))
	base := protocol.HandleEmit(request)
	if base.Status != protocol.StatusSucceeded {
		t.Fatal(base.Diagnostics)
	}
	for _, test := range []struct {
		name  string
		edit  func([]byte) []byte
		valid bool
	}{
		{"unchanged", func(data []byte) []byte { return data }, true},
		{"whitespace", func(data []byte) []byte { return append(data, '\n', '\t') }, true},
		{"second document", func(data []byte) []byte { return append(data, []byte(` {"extra":true}`)...) }, false},
		{"trailing garbage", func(data []byte) []byte { return append(data, []byte(` invalid`)...) }, false},
		{"unknown plan field", func(data []byte) []byte {
			return append(bytes.TrimSuffix(bytes.TrimSpace(data), []byte("}")), []byte(`,"unknown":true}`)...)
		}, false},
		{"unknown statement field", func(data []byte) []byte {
			return bytes.Replace(data, []byte(`"query":`), []byte(`"unknown":true,"query":`), 1)
		}, false},
		{"unknown argument field", func(data []byte) []byte {
			return bytes.Replace(data, []byte(`"Kind":`), []byte(`"unknown":true,"Kind":`), 1)
		}, false},
		{"invalid timestamp component", func(data []byte) []byte {
			return bytes.Replace(data, []byte(`"nanoseconds":0`), []byte(`"nanoseconds":-1`), 1)
		}, false},
		{"unknown timestamp component", func(data []byte) []byte {
			return bytes.Replace(data, []byte(`"nanoseconds":0`), []byte(`"nanoseconds":0,"unknown":true`), 1)
		}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := cloneEmitResponse(base)
			var path, digest string
			for i := range response.Output.Artifacts {
				artifact := &response.Output.Artifacts[i]
				if artifact.Plan != nil {
					artifact.Bytes = test.edit(append([]byte(nil), artifact.Bytes...))
					artifact.Digest = postgres.DigestSQL(string(artifact.Bytes))
					path, digest = artifact.Path, artifact.Digest
				}
			}
			if path == "" {
				t.Fatal("missing plan artifact")
			}
			linked := false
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
						linked = true
					}
				}
				manifest["artifacts"], _ = json.Marshal(entries)
				artifact.Bytes, _ = json.Marshal(manifest)
				artifact.Digest = postgres.DigestSQL(string(artifact.Bytes))
			}
			if !linked {
				t.Fatal("missing manifest entry")
			}
			refreshEmitOutputDigest(t, &response)
			err := protocol.ValidateEmitResponse(request, response)
			if test.valid && err != nil {
				t.Fatal(err)
			}
			if !test.valid && (err == nil || !strings.Contains(err.Error(), "invalid staged plan")) {
				t.Fatalf("malformed plan reached acceptance or failed for unrelated evidence: %v", err)
			}
		})
	}
}
