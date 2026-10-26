package compiler_test

import (
	"reflect"
	"strings"
	"testing"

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
	found := false
	for _, artifact := range emitted.Output.Artifacts {
		if artifact.Query != nil && artifact.Query.ID == "advance" {
			found = strings.Contains(string(artifact.Bytes), expected)
		}
	}
	if !found {
		t.Fatal("guard SQL lost expected-revision predicate, increment or parameter order")
	}
	writeAggregateArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")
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
