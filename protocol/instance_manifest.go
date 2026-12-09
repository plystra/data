package protocol

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/plystra/data/declaration"
	"github.com/plystra/data/migration"
)

// ParseInstanceManifest validates historical ownership evidence independently
// of current authored intent. Callers must still verify every listed file.
func ParseInstanceManifest(content []byte) (InstanceManifest, error) {
	var manifest InstanceManifest
	if len(content) == 0 || len(content) > MaxArtifactBytes {
		return manifest, fmt.Errorf("invalid instance manifest size")
	}
	if err := decodeRequest(content, &manifest); err != nil {
		return InstanceManifest{}, err
	}
	if manifest.Schema != "plystra.data-instance-manifest/v1" || !safePath(manifest.Resource) || strings.Contains(manifest.Resource, "/") ||
		manifest.ResourceContract != "data.database/v1" || manifest.Provider != "github.com/plystra/data/postgres.New" || manifest.Backend != postgresBackend ||
		validateCompilerIdentity(manifest.Compiler) != nil ||
		!validDigest(manifest.AnalyzeDigest) || !validDigest(manifest.InputDigest) || !validDigest(manifest.FrozenModelDigest) ||
		len(manifest.MemberModels) == 0 || len(manifest.MemberModels) > 1024 || len(manifest.Artifacts) == 0 || len(manifest.Artifacts) >= MaxArtifacts {
		return InstanceManifest{}, fmt.Errorf("invalid instance manifest identity or inventory")
	}
	owners := make([]string, 0, len(manifest.MemberModels))
	for member, digest := range manifest.MemberModels {
		if !declaration.ValidMemberID(member) || !validDigest(digest) {
			return InstanceManifest{}, fmt.Errorf("invalid instance manifest member")
		}
		owners = append(owners, member)
	}
	sort.Strings(owners)
	prefix := "dataaccess/" + manifest.Resource + "/"
	seen := map[string]bool{}
	var definitions []migration.Definition
	previous := ""
	for _, entry := range manifest.Artifacts {
		if !safePath(entry.Path) || len(entry.Path) > MaxArtifactPathBytes || !strings.HasPrefix(entry.Path, prefix) ||
			entry.Path <= previous || seen[strings.ToLower(entry.Path)] || entry.Mode != 0o644 || !validDigest(entry.Digest) || len(entry.OwningMembers) == 0 {
			return InstanceManifest{}, fmt.Errorf("invalid instance manifest artifact")
		}
		previous = entry.Path
		seen[strings.ToLower(entry.Path)] = true
		for index, owner := range entry.OwningMembers {
			if _, exists := manifest.MemberModels[owner]; !exists || (index > 0 && owner <= entry.OwningMembers[index-1]) {
				return InstanceManifest{}, fmt.Errorf("invalid instance manifest artifact owner")
			}
		}
		relative := strings.TrimPrefix(entry.Path, prefix)
		if relative == "schema/schema.sql" {
			if !reflect.DeepEqual(entry.OwningMembers, owners) || entry.Query != nil || entry.Plan != nil || entry.Migration != nil {
				return InstanceManifest{}, fmt.Errorf("invalid schema ownership")
			}
			continue
		}
		if len(entry.OwningMembers) != 1 {
			return InstanceManifest{}, fmt.Errorf("invalid member artifact ownership")
		}
		owner := entry.OwningMembers[0]
		switch {
		case entry.Query != nil && entry.Plan == nil && entry.Migration == nil:
			if !safePath(entry.Query.ID) || strings.Contains(entry.Query.ID, "/") || relative != "queries/"+owner+"/"+entry.Query.ID+".sql" {
				return InstanceManifest{}, fmt.Errorf("invalid query ownership")
			}
		case entry.Plan != nil && entry.Query == nil && entry.Migration == nil:
			if !safePath(entry.Plan.ID) || strings.Contains(entry.Plan.ID, "/") || relative != "plans/"+owner+"/"+entry.Plan.ID+".json" {
				return InstanceManifest{}, fmt.Errorf("invalid plan ownership")
			}
		case entry.Migration != nil && entry.Query == nil && entry.Plan == nil:
			definition := *entry.Migration
			if definition.Identity.Member != owner || relative != "migrations/"+owner+"/"+definition.Identity.Name+".sql" || definition.ArtifactDigest != entry.Digest || !validDigest(definition.LogicalDigest) {
				return InstanceManifest{}, fmt.Errorf("invalid migration ownership")
			}
			definitions = append(definitions, definition)
		default:
			if entry.Query != nil || entry.Plan != nil || entry.Migration != nil || relative != "providers/"+owner+"/provider.go" {
				return InstanceManifest{}, fmt.Errorf("unknown instance manifest artifact")
			}
		}
	}
	if !seen[strings.ToLower(prefix+"schema/schema.sql")] {
		return InstanceManifest{}, fmt.Errorf("instance manifest has no schema")
	}
	if _, err := migration.Build(migration.Request{Target: "postgres:installed-inventory", Backend: manifest.Backend, Compiler: compilerDigest(manifest.Compiler), Definitions: definitions}); err != nil {
		return InstanceManifest{}, err
	}
	return manifest, nil
}
