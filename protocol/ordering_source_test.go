package protocol_test

import (
	"bytes"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/declaration"
	"github.com/plystra/data/protocol"
)

func TestEmitOrderingRetainsSourceColumnWithCollidingOutput(t *testing.T) {
	request := typedAccessEmitRequest(t)
	root := &request.Analyze.Roots[0]
	tables := root.Model.Tables
	tables[0].Columns = append(tables[0].Columns, declaration.Column{ID: "score", Type: declaration.TypeInt64})
	query := root.Model.Queries[0]
	query.Parameters, query.Predicate = nil, declaration.Predicate{}
	query.Projection = []declaration.Projection{{Column: "id", Alias: "source-id"}, {Column: "score", Alias: "id"}}
	query.Results = []declaration.ResultField{{ID: "id", Source: "source-id", Type: declaration.TypeInt64, GoField: "Key"}, {ID: "score", Source: "id", Type: declaration.TypeInt64, GoField: "Score"}}
	query.Ordering = []declaration.Ordering{{Column: "id", Direction: declaration.OrderingAscending}}
	query.HasLimit, query.Limit = true, 1
	root.Model = normalized(t, declaration.Member[struct{}]{Namespace: root.Model.Namespace, Tables: tables, Queries: []declaration.Query{query}})
	var err error
	request.Analyze.Digest, err = analyzer.ResultDigest(request.Analyze.Roots, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	request.AnalyzeDigest = request.Analyze.Digest
	refreshEmitDigest(t, &request)
	var input, output bytes.Buffer
	if err := protocol.WriteFrame(&input, request); err != nil {
		t.Fatal(err)
	}
	if err := protocol.Run(&input, &output); err != nil {
		t.Fatal(err)
	}
	var response protocol.EmitResponse
	if err := protocol.ReadFrame(&output, &response); err != nil || response.Status != protocol.StatusSucceeded {
		t.Fatal("source ordering emission failed", err, response.Diagnostics)
	}
	seenQuery, seenProvider := false, false
	for _, artifact := range response.Output.Artifacts {
		if artifact.Query != nil {
			seenQuery = bytes.Contains(artifact.Bytes, []byte(`ORDER BY "accounts"."id" ASC LIMIT 1;`))
		}
		if artifact.Path == "dataaccess/database.primary/providers/accounts.user/v1/provider.go" {
			seenProvider = bytes.Contains(artifact.Bytes, []byte(`ORDER BY \"accounts\".\"id\" ASC LIMIT 1;`))
		}
	}
	if !seenQuery || !seenProvider {
		t.Fatal("query or generated provider lost source ordering")
	}
	if err := protocol.ValidateEmitResponse(request, response); err != nil {
		t.Fatal(err)
	}
}
