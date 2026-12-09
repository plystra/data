package project

import (
	"context"
	"errors"
	"io/fs"
	"os"

	"github.com/plystra/data/protocol"
)

func replaceGenerated(ctx context.Context, root, stagedRoot *os.Root, stage string, stagedIdentity, previousIdentity fs.FileInfo, previous []protocol.StagedArtifact, plan EmitPlan) error {
	old := EmitPlan{Response: protocol.EmitResponse{Output: protocol.EmitOutput{Artifacts: previous}}}
	if err := checkInstalledGeneration(ctx, root, previousIdentity, old); err != nil {
		return err
	}
	previousRoot, err := root.OpenRoot("dataaccess")
	if err != nil {
		return ErrGeneratedPath
	}
	defer previousRoot.Close()
	backup := stage + "-previous"
	uncertain := func(cause error) error {
		return &IndeterminateInstallation{Stage: stage, Backup: backup, Cause: cause}
	}
	attempted, err := renameGenerated(root, previousRoot, "dataaccess", backup, previousIdentity)
	if err != nil {
		if attempted && checkInstalledGeneration(context.WithoutCancel(ctx), root, previousIdentity, old) != nil {
			return uncertain(err)
		}
		return errors.Join(ErrAtomicInstall, err)
	}
	// A confirmed failure before publication restores the same old directory.
	// Unknown names, changed evidence or an uncertain native rename never grant
	// authority to overwrite another writer's tree.
	restore := func(cause error) error {
		cleanup := context.WithoutCancel(ctx)
		if checkGenerationAt(cleanup, root, backup, previousIdentity, old) != nil ||
			checkGenerationAt(cleanup, root, stage, stagedIdentity, plan) != nil {
			return uncertain(cause)
		}
		if _, err := root.Lstat("dataaccess"); !errors.Is(err, fs.ErrNotExist) {
			return uncertain(cause)
		}
		if _, err := renameGenerated(root, previousRoot, backup, "dataaccess", previousIdentity); err != nil {
			return uncertain(errors.Join(cause, err))
		}
		if err := checkInstalledGeneration(cleanup, root, previousIdentity, old); err != nil {
			return uncertain(errors.Join(cause, err))
		}
		return cause
	}
	if err := checkGenerationAt(ctx, root, backup, previousIdentity, old); err != nil {
		return restore(err)
	}
	if err := checkGenerationAt(ctx, root, stage, stagedIdentity, plan); err != nil {
		return restore(err)
	}
	if err := ctx.Err(); err != nil {
		return restore(err)
	}
	if len(plan.Response.Output.Artifacts) == 0 {
		if _, err := root.Lstat("dataaccess"); !errors.Is(err, fs.ErrNotExist) {
			return uncertain(ErrGeneratedPath)
		}
		if err := root.RemoveAll(backup); err != nil {
			return uncertain(err)
		}
		return nil
	}
	attempted, err = renameGenerated(root, stagedRoot, stage, "dataaccess", stagedIdentity)
	if err != nil {
		if attempted && checkGenerationAt(context.WithoutCancel(ctx), root, stage, stagedIdentity, plan) != nil {
			return uncertain(err)
		}
		return restore(errors.Join(ErrAtomicInstall, err))
	}
	if err := checkInstalledGeneration(ctx, root, stagedIdentity, plan); err != nil {
		return uncertain(err)
	}
	if err := checkGenerationAt(ctx, root, backup, previousIdentity, old); err != nil {
		return uncertain(err)
	}
	if err := root.RemoveAll(backup); err != nil {
		return uncertain(err)
	}
	return nil
}
