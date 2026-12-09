package protocol_test

import (
	"encoding/json"
	"testing"

	"github.com/plystra/data/protocol"
)

func TestInstanceManifestValidatesHistoricalOwnership(t *testing.T) {
	request, retained := historicalEmitRequest(t)
	request.MigrationHistory[0].History.Applied = nil
	refreshEmitDigest(t, &request)
	response := protocol.HandleEmit(request)
	if response.Status != protocol.StatusSucceeded {
		t.Fatalf("artifact-only history rejected: %#v", response.Diagnostics)
	}
	content := response.Output.Artifacts[0].Bytes
	manifest, err := protocol.ParseInstanceManifest(content)
	if err != nil || manifest.Compiler != request.Compiler {
		t.Fatalf("parse historical ownership: %#v, %v", manifest, err)
	}
	if manifest.Artifacts[0].Migration == nil || manifest.Artifacts[0].Migration.Compiler != retained.Definition.Compiler {
		t.Fatal("retained migration was relabeled with current compiler")
	}
	for _, change := range []struct {
		name  string
		apply func(*protocol.InstanceManifest)
	}{
		{"schema", func(m *protocol.InstanceManifest) { m.Schema = "future" }},
		{"resource escape", func(m *protocol.InstanceManifest) { m.Resource = "../outside" }},
		{"compiler", func(m *protocol.InstanceManifest) { m.Compiler.ModuleChecksum = "" }},
		{"provenance", func(m *protocol.InstanceManifest) { m.AnalyzeDigest = "" }},
		{"member", func(m *protocol.InstanceManifest) { m.MemberModels["invalid"] = m.InputDigest }},
		{"duplicate", func(m *protocol.InstanceManifest) { m.Artifacts = append(m.Artifacts, m.Artifacts[0]) }},
		{"unknown artifact", func(m *protocol.InstanceManifest) { m.Artifacts[0].Path = "dataaccess/database.primary/notes.txt" }},
		{"missing schema", func(m *protocol.InstanceManifest) { m.Artifacts = m.Artifacts[:len(m.Artifacts)-1] }},
		{"mode", func(m *protocol.InstanceManifest) { m.Artifacts[0].Mode = 0o755 }},
		{"owner", func(m *protocol.InstanceManifest) { m.Artifacts[0].OwningMembers = []string{"unowned.member/v1"} }},
		{"migration digest", func(m *protocol.InstanceManifest) { m.Artifacts[0].Migration.ArtifactDigest = m.InputDigest }},
		{"migration backend", func(m *protocol.InstanceManifest) { m.Artifacts[0].Migration.Backend = "other/v1" }},
	} {
		t.Run(change.name, func(t *testing.T) {
			var candidate protocol.InstanceManifest
			if err := json.Unmarshal(content, &candidate); err != nil {
				t.Fatal(err)
			}
			change.apply(&candidate)
			encoded, err := json.Marshal(candidate)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := protocol.ParseInstanceManifest(encoded); err == nil {
				t.Fatal("invalid ownership accepted")
			}
		})
	}
	for _, encoded := range [][]byte{append(append([]byte(nil), content...), []byte(" {}")...), []byte(`{"schema":"plystra.data-instance-manifest/v1","unknown":true}`)} {
		if _, err := protocol.ParseInstanceManifest(encoded); err == nil {
			t.Fatal("malformed manifest accepted")
		}
	}
}
