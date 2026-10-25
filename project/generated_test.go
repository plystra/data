package project_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/plystra/data/project"
	"github.com/plystra/data/protocol"
)

func TestFirstInstallPublishesWholeTreeAndIsIdempotent(t *testing.T) {
	root, plan := generatedFixture(t)
	checked := false
	result, err := project.InstallGenerated(t.Context(), root, plan, func(context.Context) error {
		checked = true
		if _, err := os.Stat(filepath.Join(root, "dataaccess")); !os.IsNotExist(err) {
			t.Fatal("tree became visible before commit")
		}
		stages, err := filepath.Glob(filepath.Join(root, ".plystra-data-stage-*"))
		if err != nil || len(stages) != 1 {
			t.Fatalf("private staging = %v, %v", stages, err)
		}
		for _, artifact := range plan.Response.Output.Artifacts {
			name := filepath.Join(stages[0], strings.TrimPrefix(artifact.Path, "dataaccess/"))
			if content, err := os.ReadFile(name); err != nil || string(content) != string(artifact.Bytes) {
				t.Fatalf("incomplete staging: %s, %v", artifact.Path, err)
			}
		}
		return nil
	})
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		if !errors.Is(err, project.ErrAtomicInstall) {
			t.Fatalf("unsupported atomic install = %v", err)
		}
		return
	}
	if err != nil || !checked || !result.Installed || result.Artifacts != len(plan.Response.Output.Artifacts) {
		t.Fatalf("install = %#v, %v", result, err)
	}
	if err := project.CheckGenerated(t.Context(), root, plan); err != nil {
		t.Fatal(err)
	}
	before := snapshotGenerated(t, root)
	info, _ := os.Stat(filepath.Join(root, "dataaccess"))
	result, err = project.InstallGenerated(t.Context(), root, plan, func(context.Context) error { return nil })
	after, _ := os.Stat(filepath.Join(root, "dataaccess"))
	if err != nil || result.Installed || !os.SameFile(info, after) || !reflect.DeepEqual(before, snapshotGenerated(t, root)) {
		t.Fatalf("idempotent install wrote files: %#v, %v", result, err)
	}
	assertNoStage(t, root)
}

func TestFirstInstallFailureAndCancellationPublishNothing(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		return
	}
	for _, failure := range []string{"recheck", "cancel", "staging tamper", "concurrent destination"} {
		t.Run(failure, func(t *testing.T) {
			root, plan := generatedFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			result, err := project.InstallGenerated(ctx, root, plan, func(context.Context) error {
				switch failure {
				case "recheck":
					return project.ErrEmitInput
				case "cancel":
					cancel()
				case "staging tamper":
					stages, _ := filepath.Glob(filepath.Join(root, ".plystra-data-stage-*"))
					if len(stages) != 1 {
						t.Fatalf("missing staging: %v", stages)
					}
					if err := os.WriteFile(filepath.Join(stages[0], "unknown"), []byte("untouched"), 0o644); err != nil {
						t.Fatal(err)
					}
				case "concurrent destination":
					// Even an empty unknown directory must not be replaced.
					if err := os.Mkdir(filepath.Join(root, "dataaccess"), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				return nil
			})
			if err == nil || result.Installed {
				t.Fatalf("failed operation succeeded: %#v, %v", result, err)
			}
			if failure == "concurrent destination" {
				entries, err := os.ReadDir(filepath.Join(root, "dataaccess"))
				if err != nil || len(entries) != 0 {
					t.Fatal("concurrent destination was overwritten")
				}
			} else if _, err := os.Stat(filepath.Join(root, "dataaccess")); !os.IsNotExist(err) {
				t.Fatal("failed operation published output")
			}
			assertNoStage(t, root)
		})
	}
	root, plan := generatedFixture(t)
	plan.Response.Output.Artifacts[0].OwningMembers = []string{"unowned.member/v1"}
	if _, err := project.InstallGenerated(t.Context(), root, plan, func(context.Context) error { t.Fatal("invalid plan reached recheck"); return nil }); !errors.Is(err, project.ErrCompilerResponse) {
		t.Fatalf("invalid provenance accepted: %v", err)
	}
	assertNoStage(t, root)
}

func TestFirstInstallIdentityRaceNeverPublishesUnvalidatedSuccess(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		return
	}
	for _, identical := range []bool{false, true} {
		t.Run(fmt.Sprint(identical), func(t *testing.T) {
			root, plan := generatedFixture(t)
			var stage string
			saved := filepath.Join(root, "validated-evidence")
			ctx := &generationCommitContext{Context: t.Context(), root: root}
			ctx.change = func() {
				stages, err := filepath.Glob(filepath.Join(root, ".plystra-data-stage-*"))
				if err != nil || len(stages) != 1 {
					t.Fatalf("staging inventory = %v, %v", stages, err)
				}
				stage = stages[0]
				if err := os.Rename(stage, saved); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(stage, 0o755); err != nil {
					t.Fatal(err)
				}
				if identical {
					writeGeneratedTree(t, stage, plan)
				} else if err := os.WriteFile(filepath.Join(stage, "unvalidated.txt"), []byte("preserve replacement"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			result, err := project.InstallGenerated(ctx, root, plan, func(context.Context) error { ctx.enabled.Store(true); return nil })
			if !ctx.fired.Load() || err == nil || result.Installed {
				t.Fatalf("identity race succeeded: %#v, %v", result, err)
			}
			if runtime.GOOS == "linux" {
				if !errors.Is(err, project.ErrInstallationIndeterminate) {
					t.Fatalf("Linux uncertain commit = %v", err)
				}
				stage = filepath.Join(root, "dataaccess")
			} else if _, err := os.Stat(filepath.Join(root, "dataaccess")); !os.IsNotExist(err) {
				t.Fatal("Windows published a replaced staging name")
			}
			if identical {
				if !reflect.DeepEqual(snapshotGenerated(t, saved), snapshotGenerated(t, stage)) {
					t.Fatal("identical replacement evidence changed")
				}
			} else if content, err := os.ReadFile(filepath.Join(stage, "unvalidated.txt")); err != nil || string(content) != "preserve replacement" {
				t.Fatalf("replacement evidence lost: %v", err)
			}
			if len(snapshotGenerated(t, saved)) <= 1 {
				t.Fatal("validated staging evidence was removed")
			}
		})
	}
}

func TestFirstInstallMovedRootIsIndeterminate(t *testing.T) {
	if runtime.GOOS != "linux" {
		return
	}
	root, plan := generatedFixture(t)
	moved := root + "-moved"
	t.Cleanup(func() { _ = os.RemoveAll(moved) })
	ctx := &generationCommitContext{Context: t.Context(), root: root}
	ctx.change = func() {
		if err := os.Rename(root, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(root, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "sentinel"), []byte("new root"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	result, err := project.InstallGenerated(ctx, root, plan, func(context.Context) error { ctx.enabled.Store(true); return nil })
	if !ctx.fired.Load() || !errors.Is(err, project.ErrInstallationIndeterminate) || result.Installed {
		t.Fatalf("moved Project succeeded: %#v, %v", result, err)
	}
	if content, err := os.ReadFile(filepath.Join(root, "sentinel")); err != nil || string(content) != "new root" {
		t.Fatal("replacement Project root changed")
	}
	if err := project.CheckGenerated(t.Context(), moved, plan); err != nil {
		t.Fatalf("moved installation evidence lost: %v", err)
	}
}

func TestFirstInstallPostCommitVerificationPreservesEvidence(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		return
	}
	for _, change := range []string{"content", "identity", "cancel"} {
		t.Run(change, func(t *testing.T) {
			root, plan := generatedFixture(t)
			parent, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx := &generationCommitContext{Context: parent, root: root, afterCommit: true}
			var evidence map[string]string
			var originalStage string
			ctx.change = func() {
				switch change {
				case "content":
					if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(plan.Response.Output.Artifacts[0].Path)), []byte("preserve changed artifact"), 0o644); err != nil {
						t.Fatal(err)
					}
				case "identity":
					if err := os.Rename(filepath.Join(root, "dataaccess"), filepath.Join(root, originalStage)); err != nil {
						t.Fatal(err)
					}
					writeGeneratedFixture(t, root, plan)
				case "cancel":
					cancel()
				}
				evidence = snapshotGenerated(t, root)
			}
			result, err := project.InstallGenerated(ctx, root, plan, func(context.Context) error {
				stages, err := filepath.Glob(filepath.Join(root, ".plystra-data-stage-*"))
				if err != nil || len(stages) != 1 {
					t.Fatalf("staging inventory = %v, %v", stages, err)
				}
				originalStage = filepath.Base(stages[0])
				ctx.enabled.Store(true)
				return nil
			})
			var uncertain *project.IndeterminateInstallation
			if !ctx.fired.Load() || !errors.Is(err, project.ErrInstallationIndeterminate) || !errors.As(err, &uncertain) || result.Installed {
				t.Fatalf("post-commit %s succeeded: %#v, %v", change, result, err)
			}
			if uncertain.Stage != originalStage || !reflect.DeepEqual(evidence, snapshotGenerated(t, root)) {
				t.Fatal("indeterminate installation lost or changed evidence")
			}
			if change == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatalf("lost cancellation cause: %v", err)
			}
		})
	}
}

func TestFirstInstallConcurrentIdenticalDestinationIsRefusedWithoutChanges(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		return
	}
	root, plan := generatedFixture(t)
	var existing map[string]string
	result, err := project.InstallGenerated(t.Context(), root, plan, func(context.Context) error {
		writeGeneratedFixture(t, root, plan)
		existing = snapshotGenerated(t, filepath.Join(root, "dataaccess"))
		return nil
	})
	if !errors.Is(err, project.ErrAtomicInstall) || errors.Is(err, project.ErrInstallationIndeterminate) || result.Installed {
		t.Fatalf("concurrent destination result = %#v, %v", result, err)
	}
	if !reflect.DeepEqual(existing, snapshotGenerated(t, filepath.Join(root, "dataaccess"))) {
		t.Fatal("concurrent identical destination was changed")
	}
	assertNoStage(t, root)
}

// Err provides a deterministic scheduling barrier at the final pre-commit
// cancellation check or the first post-commit tree check, without production hooks.
type generationCommitContext struct {
	context.Context
	root        string
	afterCommit bool
	change      func()
	enabled     atomic.Bool
	fired       atomic.Bool
}

func (ctx *generationCommitContext) Err() error {
	if ctx.enabled.Load() && !ctx.fired.Load() {
		pc, _, _, _ := runtime.Caller(1)
		caller := runtime.FuncForPC(pc)
		_, statErr := os.Stat(filepath.Join(ctx.root, "dataaccess"))
		ready := ctx.afterCommit && statErr == nil
		if !ctx.afterCommit && caller != nil && strings.HasSuffix(caller.Name(), "project.InstallGenerated") {
			ready = true
		}
		if ready && ctx.fired.CompareAndSwap(false, true) {
			ctx.change()
		}
	}
	return ctx.Context.Err()
}

func TestGeneratedCheckRejectsAllDriftAndNeverRepairs(t *testing.T) {
	for _, change := range []string{"missing", "content", "manifest ownership", "extra file", "extra directory", "mode", "file replaced by directory"} {
		t.Run(change, func(t *testing.T) {
			root, plan := generatedFixture(t)
			writeGeneratedFixture(t, root, plan)
			name := filepath.Join(root, filepath.FromSlash(plan.Response.Output.Artifacts[0].Path))
			switch change {
			case "missing":
				if err := os.Remove(name); err != nil {
					t.Fatal(err)
				}
			case "content":
				if err := os.WriteFile(name, []byte("changed"), 0o644); err != nil {
					t.Fatal(err)
				}
			case "manifest ownership":
				content, _ := os.ReadFile(name)
				changed := strings.ReplaceAll(string(content), "accounts.user/v1", "unowned.member/v1")
				if changed == string(content) {
					t.Fatal("manifest fixture has no ownership")
				}
				if err := os.WriteFile(name, []byte(changed), 0o644); err != nil {
					t.Fatal(err)
				}
			case "extra file":
				if err := os.WriteFile(filepath.Join(root, "dataaccess", "unknown"), []byte("preserve"), 0o644); err != nil {
					t.Fatal(err)
				}
			case "extra directory":
				if err := os.Mkdir(filepath.Join(root, "dataaccess", "unknown"), 0o755); err != nil {
					t.Fatal(err)
				}
			case "mode":
				if err := os.Chmod(name, 0o444); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(name, 0o644)
			case "file replaced by directory":
				if err := os.Remove(name); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(name, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			before := snapshotGenerated(t, root)
			if err := project.CheckGenerated(t.Context(), root, plan); !errors.Is(err, project.ErrGeneratedDrift) {
				t.Fatalf("%s drift = %v", change, err)
			}
			if _, err := project.InstallGenerated(t.Context(), root, plan, func(context.Context) error { return nil }); !errors.Is(err, project.ErrGeneratedDrift) {
				t.Fatalf("%s was overwritten: %v", change, err)
			}
			if !reflect.DeepEqual(before, snapshotGenerated(t, root)) {
				t.Fatal("drift operation changed existing files")
			}
			assertNoStage(t, root)
		})
	}
}

func TestGeneratedPathsRejectLinksAndEscapes(t *testing.T) {
	root, plan := generatedFixture(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "sentinel"), []byte("preserve"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "dataaccess")
	createGeneratedDirectoryLink(t, link, outside)
	if err := project.CheckGenerated(t.Context(), root, plan); !errors.Is(err, project.ErrGeneratedPath) {
		t.Fatalf("linked output check = %v", err)
	}
	if _, err := project.InstallGenerated(t.Context(), root, plan, func(context.Context) error { return nil }); !errors.Is(err, project.ErrGeneratedPath) {
		t.Fatalf("linked output install = %v", err)
	}
	if content, _ := os.ReadFile(filepath.Join(outside, "sentinel")); string(content) != "preserve" {
		t.Fatal("outside file changed")
	}
	projectLink := filepath.Join(t.TempDir(), "linked-project")
	createGeneratedDirectoryLink(t, projectLink, root)
	if err := project.CheckGenerated(t.Context(), projectLink, plan); !errors.Is(err, project.ErrGeneratedPath) {
		t.Fatalf("linked Project root = %v", err)
	}
	plan.Response.Output.Artifacts[0].Path = "dataaccess/../../outside"
	if _, err := project.InstallGenerated(t.Context(), root, plan, func(context.Context) error { return nil }); !errors.Is(err, project.ErrCompilerResponse) {
		t.Fatalf("escaping path accepted: %v", err)
	}
}

func generatedFixture(t *testing.T) (string, project.EmitPlan) {
	t.Helper()
	analysis, response, assignments, configured := emitInputs(t)
	request, err := project.PrepareEmitRequest("example.com/app", analysis, response, assignments, configured)
	if err != nil {
		t.Fatal(err)
	}
	plan := project.EmitPlan{Request: request, Response: protocol.HandleEmit(request)}
	if err := protocol.ValidateEmitResponse(plan.Request, plan.Response); err != nil || plan.Response.Status != protocol.StatusSucceeded {
		t.Fatalf("emit fixture: %v", err)
	}
	return t.TempDir(), plan
}

func writeGeneratedFixture(t *testing.T, root string, plan project.EmitPlan) {
	t.Helper()
	writeGeneratedTree(t, filepath.Join(root, "dataaccess"), plan)
}

func writeGeneratedTree(t *testing.T, tree string, plan project.EmitPlan) {
	t.Helper()
	for _, artifact := range plan.Response.Output.Artifacts {
		name := filepath.Join(tree, filepath.FromSlash(strings.TrimPrefix(artifact.Path, "dataaccess/")))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, artifact.Bytes, os.FileMode(artifact.Mode)); err != nil {
			t.Fatal(err)
		}
	}
}

func assertNoStage(t *testing.T, root string) {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(root, ".plystra-data-stage-*"))
	if err != nil || len(names) != 0 {
		t.Fatalf("private staging remains: %v, %v", names, err)
	}
}

func snapshotGenerated(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	if err := filepath.WalkDir(root, func(name string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(root, name)
		if entry.IsDir() {
			files[relative] = "directory"
			return nil
		}
		content, err := os.ReadFile(name)
		files[relative] = info.Mode().String() + ":" + string(content)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

func createGeneratedDirectoryLink(t *testing.T, name, target string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		command := exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", name, target)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("create test junction: %v: %s", err, output)
		}
	} else if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}
