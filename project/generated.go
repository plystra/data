package project

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/plystra/data/protocol"
)

var (
	ErrGeneratedDrift            = errors.New("Data generated output differs; existing files will not be overwritten")
	ErrGeneratedPath             = errors.New("Data generated path is unsafe or unavailable")
	ErrAtomicInstall             = errors.New("Data transactional installation is unavailable")
	ErrInstallationIndeterminate = errors.New("Data installation outcome is indeterminate")
)

// IndeterminateInstallation preserves the evidence location after an uncertain
// native commit. It never asserts that filesystem changes were rolled back.
type IndeterminateInstallation struct {
	Stage  string
	Backup string
	Cause  error
}

func (e *IndeterminateInstallation) Error() string {
	return fmt.Sprintf("%s: %v; preserve dataaccess and staging %s (backup %s, including moved directories); inspect before retrying; no rollback claimed", ErrInstallationIndeterminate, e.Cause, e.Stage, e.Backup)
}

func (e *IndeterminateInstallation) Unwrap() []error {
	return []error{ErrInstallationIndeterminate, e.Cause}
}

// GeneratedDrift identifies a Project-relative mismatch without exposing bytes.
type GeneratedDrift struct{ Path, Reason string }

func (e *GeneratedDrift) Error() string {
	return fmt.Sprintf("%s: %s (%s)", ErrGeneratedDrift, e.Path, e.Reason)
}
func (e *GeneratedDrift) Unwrap() error { return ErrGeneratedDrift }

type GenerationResult struct {
	Installed    bool   `json:"installed"`
	Artifacts    int    `json:"artifacts"`
	InputDigest  string `json:"input_digest"`
	OutputDigest string `json:"output_digest"`
}

// InstallGenerated publishes a complete validated tree, preserving migrations.
// Recheck must verify the current compiler, source and configuration inputs.
// Existing identical output is accepted without any write. Updates require an
// intact previous ownership inventory and retain the old tree until verified.
func InstallGenerated(ctx context.Context, projectRoot string, plan EmitPlan, recheck func(context.Context) error) (result GenerationResult, err error) {
	if recheck == nil {
		return result, ErrEmitInput
	}
	if err := validateInstallPlan(plan); err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	root, err := openGenerationRoot(projectRoot)
	if err != nil {
		return result, err
	}
	defer root.Close()
	if err := checkPendingGeneration(root); err != nil {
		return GenerationResult{}, err
	}
	result = GenerationResult{Artifacts: len(plan.Response.Output.Artifacts), InputDigest: plan.Request.InputDigest, OutputDigest: plan.Response.OutputDigest}
	var previous []protocol.StagedArtifact
	var previousIdentity fs.FileInfo
	if _, statErr := root.Lstat("dataaccess"); !errors.Is(statErr, fs.ErrNotExist) {
		if statErr != nil {
			return GenerationResult{}, ErrGeneratedPath
		}
		if checkGeneratedTree(ctx, root, "dataaccess", plan) == nil {
			if err := recheck(ctx); err != nil {
				return GenerationResult{}, err
			}
			if err := checkGeneratedTree(ctx, root, "dataaccess", plan); err != nil {
				return GenerationResult{}, err
			}
			return result, ctx.Err()
		}
		previous, err = readInstalledGeneration(ctx, root)
		if err != nil {
			return GenerationResult{}, err
		}
		if err := preserveMigrations(previous, plan.Response.Output.Artifacts); err != nil {
			return GenerationResult{}, err
		}
		previousIdentity, err = root.Lstat("dataaccess")
		if err != nil {
			return GenerationResult{}, ErrGeneratedPath
		}
	}
	if previousIdentity == nil && len(plan.Response.Output.Artifacts) == 0 {
		if err := recheck(ctx); err != nil {
			return GenerationResult{}, err
		}
		if err := checkGeneratedTree(ctx, root, "dataaccess", plan); err != nil {
			return GenerationResult{}, err
		}
		return result, ctx.Err()
	}
	if !atomicInstallSupported {
		return GenerationResult{}, ErrAtomicInstall
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return GenerationResult{}, ErrAtomicInstall
	}
	stage := ".plystra-data-stage-" + hex.EncodeToString(nonce[:])
	if err := root.Mkdir(stage, 0o700); err != nil {
		return GenerationResult{}, ErrGeneratedPath
	}
	stageIdentity, err := root.Lstat(stage)
	if err != nil {
		return GenerationResult{}, ErrGeneratedPath
	}
	preserveEvidence := false
	defer func() {
		if preserveEvidence {
			return
		}
		current, statErr := root.Lstat(stage)
		if statErr != nil || unsafeGeneratedInfo(current) || !os.SameFile(stageIdentity, current) {
			err = errors.Join(err, ErrGeneratedPath)
			return
		}
		if cleanupErr := root.RemoveAll(stage); cleanupErr != nil {
			err = errors.Join(err, ErrGeneratedPath)
		}
	}()
	stagedRoot, err := root.OpenRoot(stage)
	if err != nil {
		return GenerationResult{}, ErrGeneratedPath
	}
	defer stagedRoot.Close()
	openedStage, err := stagedRoot.Stat(".")
	if err != nil || !os.SameFile(stageIdentity, openedStage) {
		return GenerationResult{}, ErrGeneratedPath
	}
	for _, artifact := range plan.Response.Output.Artifacts {
		if err := ctx.Err(); err != nil {
			return GenerationResult{}, err
		}
		relative := strings.TrimPrefix(artifact.Path, "dataaccess/")
		if err := stagedRoot.MkdirAll(path.Dir(relative), 0o755); err != nil {
			return GenerationResult{}, ErrGeneratedPath
		}
		file, err := stagedRoot.OpenFile(relative, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return GenerationResult{}, ErrGeneratedPath
		}
		_, writeErr := file.Write(artifact.Bytes)
		modeErr := file.Chmod(fs.FileMode(artifact.Mode))
		syncErr := file.Sync()
		closeErr := file.Close()
		if errors.Join(writeErr, modeErr, syncErr, closeErr) != nil {
			return GenerationResult{}, ErrGeneratedPath
		}
	}
	stageDirectory, err := stagedRoot.Open(".")
	if err != nil {
		return GenerationResult{}, ErrGeneratedPath
	}
	modeErr := stageDirectory.Chmod(0o755)
	closeErr := stageDirectory.Close()
	if errors.Join(modeErr, closeErr) != nil {
		return GenerationResult{}, ErrGeneratedPath
	}
	if err := checkGeneratedTree(ctx, root, stage, plan); err != nil {
		return GenerationResult{}, err
	}
	if err := recheck(ctx); err != nil {
		return GenerationResult{}, err
	}
	if err := validateInstallPlan(plan); err != nil {
		return GenerationResult{}, err
	}
	if err := checkGeneratedTree(ctx, root, stage, plan); err != nil {
		return GenerationResult{}, err
	}
	if err := checkRootIdentity(root); err != nil {
		return GenerationResult{}, err
	}
	currentStage, err := root.Lstat(stage)
	if err != nil || unsafeGeneratedInfo(currentStage) || !os.SameFile(stageIdentity, currentStage) {
		return GenerationResult{}, ErrGeneratedPath
	}
	if err := ctx.Err(); err != nil {
		return GenerationResult{}, err
	}
	if previousIdentity != nil {
		err := replaceGenerated(ctx, root, stagedRoot, stage, stageIdentity, previousIdentity, previous, plan)
		preserveEvidence = (err == nil && len(plan.Response.Output.Artifacts) != 0) || errors.Is(err, ErrInstallationIndeterminate)
		if err != nil {
			return GenerationResult{}, err
		}
		result.Installed = true
		return result, nil
	}
	// Once a native commit may have happened, verification failures preserve all
	// evidence. A failed name-based rename alone cannot prove a rollback.
	attempted, renameErr := renameGenerated(root, stagedRoot, stage, "dataaccess", stageIdentity)
	if renameErr != nil {
		if attempted {
			current, statErr := root.Lstat(stage)
			if statErr != nil || unsafeGeneratedInfo(current) || !os.SameFile(stageIdentity, current) || checkRootIdentity(root) != nil {
				preserveEvidence = true
				return GenerationResult{}, &IndeterminateInstallation{Stage: stage, Cause: renameErr}
			}
		}
		return GenerationResult{}, errors.Join(ErrAtomicInstall, renameErr)
	}
	preserveEvidence = true
	if err := checkInstalledGeneration(ctx, root, stageIdentity, plan); err != nil {
		return GenerationResult{}, &IndeterminateInstallation{Stage: stage, Cause: err}
	}
	result.Installed = true
	return result, nil
}

func checkInstalledGeneration(ctx context.Context, root *os.Root, identity fs.FileInfo, plan EmitPlan) error {
	return checkGenerationAt(ctx, root, "dataaccess", identity, plan)
}

func checkGenerationAt(ctx context.Context, root *os.Root, tree string, identity fs.FileInfo, plan EmitPlan) error {
	if err := checkRootIdentity(root); err != nil {
		return err
	}
	checkIdentity := func() error {
		current, err := root.Lstat(tree)
		if err != nil || unsafeGeneratedInfo(current) || !current.IsDir() || !os.SameFile(identity, current) {
			return ErrGeneratedPath
		}
		return nil
	}
	if err := checkIdentity(); err != nil {
		return err
	}
	if err := checkGeneratedTree(ctx, root, tree, plan); err != nil {
		return err
	}
	if err := checkIdentity(); err != nil {
		return err
	}
	return checkRootIdentity(root)
}

// CheckGenerated compares all expected paths, bytes, effective modes and
// compiler-validated ownership, and rejects every extra entry. It writes nothing.
func CheckGenerated(ctx context.Context, projectRoot string, plan EmitPlan) error {
	if err := validateInstallPlan(plan); err != nil {
		return err
	}
	root, err := openGenerationRoot(projectRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	return checkGeneratedTree(ctx, root, "dataaccess", plan)
}

func validateInstallPlan(plan EmitPlan) error {
	if plan.Response.Status != protocol.StatusSucceeded || protocol.ValidateEmitResponse(plan.Request, plan.Response) != nil {
		return ErrCompilerResponse
	}
	for _, artifact := range plan.Response.Output.Artifacts {
		if !strings.HasPrefix(artifact.Path, "dataaccess/") || !filepath.IsLocal(filepath.FromSlash(artifact.Path)) {
			return ErrGeneratedPath
		}
	}
	return nil
}

func checkGeneratedTree(ctx context.Context, root *os.Root, tree string, plan EmitPlan) error {
	if len(plan.Response.Output.Artifacts) == 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := root.Lstat(tree); errors.Is(err, fs.ErrNotExist) {
			return checkRootIdentity(root)
		}
	}
	files := make(map[string]protocol.StagedArtifact, len(plan.Response.Output.Artifacts))
	dirs := map[string]bool{".": true}
	for _, artifact := range plan.Response.Output.Artifacts {
		relative := strings.TrimPrefix(artifact.Path, "dataaccess/")
		files[relative] = artifact
		for parent := path.Dir(relative); parent != "."; parent = path.Dir(parent) {
			dirs[parent] = true
		}
	}
	seen := make(map[string]bool, len(files))
	var visit func(string) error
	visit = func(relative string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := path.Join(tree, relative)
		info, err := root.Lstat(name)
		if err != nil {
			return &GeneratedDrift{Path: path.Join("dataaccess", relative), Reason: "missing or unreadable entry"}
		}
		if unsafeGeneratedInfo(info) {
			return ErrGeneratedPath
		}
		if info.IsDir() {
			if !dirs[relative] {
				return &GeneratedDrift{Path: path.Join("dataaccess", relative), Reason: "extra directory"}
			}
			dir, err := root.Open(name)
			if err != nil {
				return ErrGeneratedPath
			}
			defer dir.Close()
			opened, err := dir.Stat()
			if err != nil || !os.SameFile(info, opened) {
				return ErrGeneratedPath
			}
			for {
				entries, readErr := dir.ReadDir(64)
				for _, entry := range entries {
					if err := visit(path.Join(relative, entry.Name())); err != nil {
						return err
					}
				}
				if readErr == io.EOF {
					break
				}
				if readErr != nil {
					return ErrGeneratedPath
				}
			}
			return nil
		}
		artifact, exists := files[relative]
		if !exists {
			return &GeneratedDrift{Path: path.Join("dataaccess", relative), Reason: "extra file"}
		}
		if !info.Mode().IsRegular() || !generatedModeMatches(info.Mode(), fs.FileMode(artifact.Mode)) {
			return &GeneratedDrift{Path: artifact.Path, Reason: "file type or mode changed"}
		}
		content, err := readGeneratedFile(root, name, info, protocol.MaxArtifactBytes)
		if err != nil {
			return err
		}
		digest := sha256.Sum256(content)
		if !bytes.Equal(content, artifact.Bytes) || "sha256:"+hex.EncodeToString(digest[:]) != artifact.Digest {
			return &GeneratedDrift{Path: artifact.Path, Reason: "content or provenance changed"}
		}
		seen[relative] = true
		return nil
	}
	if err := visit("."); err != nil {
		return err
	}
	if len(seen) != len(files) {
		return &GeneratedDrift{Path: "dataaccess", Reason: "artifact inventory is incomplete"}
	}
	return checkRootIdentity(root)
}

func readGeneratedFile(root *os.Root, name string, info fs.FileInfo, maximum int) ([]byte, error) {
	if unsafeGeneratedInfo(info) || !info.Mode().IsRegular() || info.Size() > int64(maximum) {
		return nil, ErrGeneratedPath
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, ErrGeneratedPath
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, ErrGeneratedPath
	}
	content, err := io.ReadAll(io.LimitReader(file, int64(maximum)+1))
	after, statErr := root.Lstat(name)
	if err != nil || statErr != nil || unsafeGeneratedInfo(after) || !os.SameFile(info, after) ||
		len(content) > maximum || int64(len(content)) != info.Size() || !info.ModTime().Equal(after.ModTime()) {
		return nil, ErrGeneratedPath
	}
	return content, nil
}

func openGenerationRoot(projectRoot string) (*os.Root, error) {
	absolute, err := filepath.Abs(projectRoot)
	if err != nil {
		return nil, ErrGeneratedPath
	}
	for current := absolute; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err != nil || !info.IsDir() || unsafeGeneratedInfo(info) {
			return nil, ErrGeneratedPath
		}
		if filepath.Dir(current) == current {
			break
		}
	}
	root, err := os.OpenRoot(absolute)
	if err != nil {
		return nil, ErrGeneratedPath
	}
	if err := checkRootIdentity(root); err != nil {
		root.Close()
		return nil, err
	}
	return root, nil
}

func checkRootIdentity(root *os.Root) error {
	for current := root.Name(); ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err != nil || !info.IsDir() || unsafeGeneratedInfo(info) {
			return ErrGeneratedPath
		}
		if filepath.Dir(current) == current {
			break
		}
	}
	info, err := os.Lstat(root.Name())
	opened, openErr := root.Stat(".")
	if err != nil || openErr != nil || unsafeGeneratedInfo(info) || !os.SameFile(info, opened) {
		return ErrGeneratedPath
	}
	return nil
}
