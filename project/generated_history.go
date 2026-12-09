package project

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"reflect"
	"sort"
	"strings"

	postgres "github.com/plystra/data/postgres/compiler"
	"github.com/plystra/data/protocol"
)

// readInstalledGeneration verifies the previous manifest's complete ownership
// set before any of its files may be retained, replaced or removed.
func readInstalledGeneration(ctx context.Context, root *os.Root) ([]protocol.StagedArtifact, error) {
	if err := checkPendingGeneration(root); err != nil {
		return nil, err
	}
	info, err := root.Lstat("dataaccess")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil || unsafeGeneratedInfo(info) || !info.IsDir() {
		return nil, ErrGeneratedPath
	}
	directory, err := root.Open("dataaccess")
	if err != nil {
		return nil, ErrGeneratedPath
	}
	defer directory.Close()
	opened, err := directory.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, ErrGeneratedPath
	}
	var artifacts []protocol.StagedArtifact
	seenResources := map[string]bool{}
	seenMembers := map[string]bool{}
	total := 0
	for {
		entries, readErr := directory.ReadDir(64)
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			resource := entry.Name()
			if !validInstanceName(resource) || seenResources[strings.ToLower(resource)] || len(seenResources) >= 1024 {
				return nil, &GeneratedDrift{Path: path.Join("dataaccess", resource), Reason: "unknown or conflicting Resource inventory"}
			}
			seenResources[strings.ToLower(resource)] = true
			resourceInfo, err := root.Lstat(path.Join("dataaccess", resource))
			if err != nil || unsafeGeneratedInfo(resourceInfo) {
				return nil, ErrGeneratedPath
			}
			if !resourceInfo.IsDir() {
				return nil, &GeneratedDrift{Path: path.Join("dataaccess", resource), Reason: "extra file"}
			}
			name := path.Join("dataaccess", resource, "manifest.json")
			manifestInfo, err := root.Lstat(name)
			if err != nil {
				return nil, &GeneratedDrift{Path: name, Reason: "missing ownership manifest"}
			}
			if !unsafeGeneratedInfo(manifestInfo) && (!manifestInfo.Mode().IsRegular() || !generatedModeMatches(manifestInfo.Mode(), 0o644)) {
				return nil, &GeneratedDrift{Path: name, Reason: "ownership manifest type or mode changed"}
			}
			content, err := readGeneratedFile(root, name, manifestInfo, protocol.MaxArtifactBytes)
			if err != nil {
				return nil, err
			}
			manifest, err := protocol.ParseInstanceManifest(content)
			if err != nil || manifest.Resource != resource {
				return nil, &GeneratedDrift{Path: name, Reason: "invalid ownership manifest"}
			}
			owners := make([]string, 0, len(manifest.MemberModels))
			for member := range manifest.MemberModels {
				if seenMembers[member] {
					return nil, &GeneratedDrift{Path: name, Reason: "conflicting member ownership"}
				}
				seenMembers[member] = true
				owners = append(owners, member)
			}
			sort.Strings(owners)
			inventory := append([]protocol.ManifestEntry(nil), manifest.Artifacts...)
			inventory = append(inventory, protocol.ManifestEntry{Path: name, Mode: 0o644, Digest: postgres.DigestSQL(string(content)), OwningMembers: owners})
			for _, item := range inventory {
				if len(artifacts) >= protocol.MaxArtifacts {
					return nil, ErrGeneratedPath
				}
				info, err := root.Lstat(item.Path)
				if err != nil {
					return nil, &GeneratedDrift{Path: item.Path, Reason: "missing owned artifact"}
				}
				if !unsafeGeneratedInfo(info) && (!info.Mode().IsRegular() || !generatedModeMatches(info.Mode(), fs.FileMode(item.Mode))) {
					return nil, &GeneratedDrift{Path: item.Path, Reason: "file type or mode changed"}
				}
				bytes, err := readGeneratedFile(root, item.Path, info, protocol.MaxArtifactBytes)
				if err != nil {
					return nil, err
				}
				total += len(bytes)
				if total > protocol.MaxFrameBytes {
					return nil, ErrGeneratedPath
				}
				artifacts = append(artifacts, protocol.StagedArtifact{Path: item.Path, Mode: item.Mode, Bytes: bytes, Digest: item.Digest, OwningMembers: item.OwningMembers,
					Resource: resource, ResourceContract: manifest.ResourceContract, Provider: manifest.Provider, Backend: manifest.Backend,
					Compiler: manifest.Compiler, FrozenModelDigest: manifest.FrozenModelDigest, Query: item.Query, Plan: item.Plan, Migration: item.Migration})
			}
		}
		if readErr != nil && readErr != io.EOF {
			return nil, ErrGeneratedPath
		}
		if readErr != nil {
			break
		}
	}
	if len(artifacts) == 0 {
		return nil, &GeneratedDrift{Path: "dataaccess", Reason: "missing ownership inventory"}
	}
	sort.Slice(artifacts, func(i, j int) bool { return artifacts[i].Path < artifacts[j].Path })
	if err := checkGeneratedTree(ctx, root, "dataaccess", EmitPlan{Response: protocol.EmitResponse{Output: protocol.EmitOutput{Artifacts: artifacts}}}); err != nil {
		return nil, err
	}
	return artifacts, nil
}

func checkPendingGeneration(root *os.Root) error {
	backups, err := fs.Glob(root.FS(), ".plystra-data-stage-*-previous")
	if err != nil {
		return ErrGeneratedPath
	}
	if len(backups) != 0 {
		return &IndeterminateInstallation{Stage: strings.TrimSuffix(backups[0], "-previous"), Backup: backups[0], Cause: ErrGeneratedPath}
	}
	return nil
}

func retainedMigrations(artifacts []protocol.StagedArtifact) []protocol.EmitMigrationHistory {
	var result []protocol.EmitMigrationHistory
	for _, artifact := range artifacts {
		if artifact.Migration == nil {
			continue
		}
		if len(result) == 0 || result[len(result)-1].Resource != artifact.Resource {
			result = append(result, protocol.EmitMigrationHistory{Resource: artifact.Resource})
		}
		item := &result[len(result)-1]
		item.History.Artifacts = append(item.History.Artifacts, postgres.Artifact{Definition: *artifact.Migration, SQL: string(artifact.Bytes)})
	}
	return result
}

func preserveMigrations(previous, next []protocol.StagedArtifact) error {
	byPath := make(map[string]protocol.StagedArtifact, len(next))
	for _, artifact := range next {
		byPath[artifact.Path] = artifact
	}
	for _, artifact := range previous {
		if artifact.Migration == nil {
			continue
		}
		current, exists := byPath[artifact.Path]
		if !exists || string(current.Bytes) != string(artifact.Bytes) || !reflect.DeepEqual(current.Migration, artifact.Migration) {
			return &GeneratedDrift{Path: artifact.Path, Reason: "retained migration cannot be removed or relabeled"}
		}
	}
	return nil
}

func bindMigrationHistory(request *protocol.EmitRequest, artifacts []protocol.StagedArtifact) error {
	request.MigrationHistory = retainedMigrations(artifacts)
	var err error
	request.InputDigest, err = protocol.EmitInputDigest(*request)
	if err != nil || protocol.ValidateEmitRequest(*request) != nil {
		return ErrEmitInput
	}
	return nil
}
