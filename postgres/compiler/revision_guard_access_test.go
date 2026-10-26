package compiler_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/project"
	"github.com/plystra/data/protocol"
)

func TestGeneratedRevisionGuardBuildsFromSource(t *testing.T) {
	directory, analysis, response := analyzeQuerySourceFixture(t, "testdata/revision-guard", "revision-guard", "example.com/revisionfixture", "", "")
	request := revisionGuardEmitRequest(t, analysis, response)
	emitted := emitAggregateAccess(t, request)
	var repeated protocol.EmitResponse
	aggregateFrame(t, request, &repeated)
	if !reflect.DeepEqual(emitted, repeated) {
		t.Fatal("unchanged revision guard changed generated artifacts")
	}
	const expected = `UPDATE "records"."records" SET "revision" = "revision" + 1 WHERE ("id" = $2) AND ("revision" = $1) RETURNING "id", "revision";`
	const claim = `UPDATE "records"."records" SET "available" = FALSE, "revision" = "revision" + 1 WHERE ("id" = $2) AND ("available" = TRUE) AND ("expires-at" > $1) RETURNING "id", "revision";`
	found, foundClaim := false, false
	for _, artifact := range emitted.Output.Artifacts {
		if artifact.Query != nil && artifact.Query.ID == "advance" {
			found = strings.Contains(string(artifact.Bytes), expected)
		}
		if artifact.Query != nil && artifact.Query.ID == "claim" {
			foundClaim = strings.Contains(string(artifact.Bytes), claim)
		}
	}
	if !found || !foundClaim {
		t.Fatal("guard SQL lost revision or availability predicates, assignments or parameter order")
	}
	writeAggregateArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")
}

func TestGeneratedConditionalClaimRejectsInvalidSource(t *testing.T) {
	for _, test := range []struct {
		name, from, to string
		code           analyzer.DiagnosticCode
	}{
		{"assignment scalar", `Kind: "bool", Set: true, Bool: false`, `Kind: "int64", Set: true, Int64: 0`, analyzer.CodeTypeCheck},
		{"request time", `At       time.Time`, `At       string`, analyzer.CodeAccessContractMismatch},
		{"missing assertion", `{ID: "claim", Query: declaration.Ref{Symbol: "claim"}, Cardinality: "exactly_one", Affected: declaration.AffectedRows{Set: true, Min: 1, Max: 1},`, `{ID: "claim", Query: declaration.Ref{Symbol: "claim"}, Cardinality: "exactly_one",`, analyzer.CodeInvalidRootShape},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, analysis, response := analyzeQuerySourceFixture(t, "testdata/revision-guard", "revision-guard", "example.com/revisionfixture", test.from, test.to)
			if response.Status != protocol.StatusRejected || response.Output.Valid {
				t.Fatal("invalid conditional claim accepted")
			}
			found := false
			for _, diagnostic := range response.Diagnostics {
				found = found || diagnostic.Code == test.code
			}
			if !found {
				t.Fatalf("missing %s diagnostic: %#v", test.code, response.Diagnostics)
			}
			assignments, resources := ungroupedHavingAssignments()
			assignments[1].MemberID = "records.member/v1"
			resources.ModulePath = "example.com/revisionfixture"
			resources.Instances[0].Provider = "example.com/revisionfixture/dataaccess.New"
			request, err := project.PrepareEmitRequest(resources.ModulePath, analysis, response, assignments, resources)
			var rejected *project.EmitAnalysisError
			if !errors.As(err, &rejected) || request.Schema != "" {
				t.Fatalf("invalid claim reached emission: %s, %v", request.Schema, err)
			}
		})
	}
}

func revisionGuardEmitRequest(t *testing.T, analysis protocol.AnalyzeRequest, response protocol.AnalyzeResponse) protocol.EmitRequest {
	t.Helper()
	assignments, resources := ungroupedHavingAssignments()
	assignments[1].MemberID = "records.member/v1"
	resources.ModulePath = "example.com/revisionfixture"
	resources.Instances[0].Provider = "example.com/revisionfixture/dataaccess.New"
	request, err := project.PrepareEmitRequest(resources.ModulePath, analysis, response, assignments, resources)
	if err != nil {
		t.Fatal(err)
	}
	return request
}
