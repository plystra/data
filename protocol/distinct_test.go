package protocol_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/declaration"
	postgres "github.com/plystra/data/postgres/compiler"
	"github.com/plystra/data/protocol"
)

func TestEmitDistinctMetadataAndTamperValidation(t *testing.T) {
	request := validEmitRequest(t)
	model := request.Analyze.Roots[0].Model
	model.Queries = []declaration.Query{{
		ID: "list", Operation: declaration.OperationSelect, Distinct: true, Table: declaration.Ref{Symbol: "accounts"},
		Projection: []declaration.Projection{{Column: "id"}},
		Results:    []declaration.ResultField{{ID: "id", Source: "id", Type: declaration.TypeInt64}},
	}}
	request.Analyze.Roots[0].Model = normalized(t, declaration.Member[struct{}]{Namespace: model.Namespace, Tables: model.Tables, Queries: model.Queries, Migrations: model.Migrations})
	var err error
	request.Analyze.Digest, err = analyzer.ResultDigest(request.Analyze.Roots, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	request.AnalyzeDigest = request.Analyze.Digest
	refreshEmitDigest(t, &request)
	response := protocol.HandleEmit(request)
	if err := protocol.ValidateEmitResponse(request, response); err != nil || response.Status != protocol.StatusSucceeded {
		t.Fatalf("DISTINCT emission: %#v: %v", response.Diagnostics, err)
	}
	queries, manifests := 0, 0
	for i := range response.Output.Artifacts {
		artifact := &response.Output.Artifacts[i]
		if artifact.Query != nil {
			queries++
			if !artifact.Query.Distinct || !bytes.Contains(artifact.Bytes, []byte("SELECT DISTINCT ")) {
				t.Fatal("staged query lost DISTINCT")
			}
			artifact.Query.Distinct = false
		}
		if strings.HasSuffix(artifact.Path, "/manifest.json") {
			manifests++
			changed := bytes.Replace(artifact.Bytes, []byte(`"distinct":true`), []byte(`"distinct":false`), 1)
			if bytes.Equal(changed, artifact.Bytes) {
				t.Fatal("manifest lost DISTINCT")
			}
			artifact.Bytes, artifact.Digest = changed, postgres.DigestSQL(string(changed))
		}
	}
	if queries != 1 || manifests != 1 {
		t.Fatalf("query/manifest inventory = %d/%d", queries, manifests)
	}
	refreshEmitOutputDigest(t, &response)
	if err := protocol.ValidateEmitResponse(request, response); err == nil {
		t.Fatal("self-consistent DISTINCT metadata tamper accepted")
	}
}
