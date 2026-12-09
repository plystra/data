package project_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/plystra/data/project"
	"github.com/plystra/data/protocol"
)

func changedGeneratedPlan(t *testing.T) project.EmitPlan {
	t.Helper()
	analysis, _, assignments, configured := emitInputs(t)
	snapshot, err := protocol.LoadSnapshot(analysis.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for i := range snapshot.Packages {
		for j := range snapshot.Packages[i].Files {
			file := &snapshot.Packages[i].Files[j]
			file.Content = []byte(strings.ReplaceAll(string(file.Content), `ID:"read"`, `ID:"browse"`))
		}
	}
	analysis.Snapshot, err = protocol.WriteSnapshot(filepath.Join(t.TempDir(), "source"), snapshot)
	if err != nil {
		t.Fatal(err)
	}
	analysis.InputDigest, err = protocol.AnalyzeInputDigest(analysis.Snapshot, analysis.Build)
	if err != nil {
		t.Fatal(err)
	}
	analyzed := protocol.HandleAnalyze(analysis)
	request, err := project.PrepareEmitRequest("example.com/app", analysis, analyzed, assignments, configured)
	if err != nil {
		t.Fatal(err)
	}
	response := protocol.HandleEmit(request)
	if response.Status != protocol.StatusSucceeded || protocol.ValidateEmitResponse(request, response) != nil {
		t.Fatalf("changed source failed emission: %#v", response.Diagnostics)
	}
	return project.EmitPlan{Request: request, Response: response}
}

func TestGeneratedEmptyOutputReplansAndRemovesFinalOwnedTree(t *testing.T) {
	root, old := generatedFixture(t)
	analysis, analyzed, _, configured := emitInputs(t)
	request, err := project.PrepareEmitRequest("example.com/app", analysis, analyzed, nil, configured)
	if err != nil {
		t.Fatal(err)
	}
	empty := project.EmitPlan{Request: request, Response: protocol.HandleEmit(request)}
	if empty.Response.Status != protocol.StatusSucceeded || len(empty.Response.Output.Artifacts) != 0 {
		t.Fatal("empty assignments emitted artifacts")
	}
	check := func(context.Context) error { return nil }
	result, err := project.InstallGenerated(t.Context(), root, empty, check)
	if err != nil || result.Installed {
		t.Fatalf("empty first generation = %#v, %v", result, err)
	}
	if err := project.CheckGenerated(t.Context(), root, empty); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "dataaccess")); !os.IsNotExist(err) {
		t.Fatal("empty generation created an unowned tree")
	}
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		return
	}
	if _, err := project.InstallGenerated(t.Context(), root, old, check); err != nil {
		t.Fatal(err)
	}
	result, err = project.InstallGenerated(t.Context(), root, empty, check)
	if err != nil || !result.Installed {
		t.Fatalf("final removal = %#v, %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(root, "dataaccess")); !os.IsNotExist(err) {
		t.Fatal("final removal left an empty tree")
	}
	if err := project.CheckGenerated(t.Context(), root, empty); err != nil {
		t.Fatal(err)
	}
	if repeated, err := project.InstallGenerated(t.Context(), root, empty, check); err != nil || repeated.Installed {
		t.Fatalf("empty regeneration = %#v, %v", repeated, err)
	}
	if _, err := project.InstallGenerated(t.Context(), root, old, check); err != nil {
		t.Fatalf("reactivation = %v", err)
	}
	assertNoStage(t, root)
}

type replacementContext struct {
	context.Context
	root        string
	afterCommit bool
	fired       bool
	change      func()
}

func (ctx *replacementContext) Err() error {
	if !ctx.fired {
		backups, _ := filepath.Glob(filepath.Join(ctx.root, ".plystra-data-stage-*-previous"))
		_, statErr := os.Stat(filepath.Join(ctx.root, "dataaccess"))
		if len(backups) == 1 && ((ctx.afterCommit && statErr == nil) || (!ctx.afterCommit && os.IsNotExist(statErr))) {
			ctx.fired = true
			ctx.change()
		}
	}
	return ctx.Context.Err()
}

func TestGeneratedUpdateRestoresOrPreservesBackup(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("native installation requires Windows or Linux")
	}
	next := changedGeneratedPlan(t)
	for _, failure := range []string{"cancel after backup", "new destination", "postcommit edit"} {
		t.Run(failure, func(t *testing.T) {
			root, old := generatedFixture(t)
			writeGeneratedFixture(t, root, old)
			original, _ := os.Stat(filepath.Join(root, "dataaccess"))
			_ = os.SameFile(original, original)
			parent, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx := &replacementContext{Context: parent, root: root, afterCommit: failure == "postcommit edit"}
			ctx.change = func() {
				switch failure {
				case "cancel after backup":
					cancel()
				case "new destination":
					if err := os.Mkdir(filepath.Join(root, "dataaccess"), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(root, "dataaccess", "sentinel"), []byte("other writer"), 0o644); err != nil {
						t.Fatal(err)
					}
				case "postcommit edit":
					if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(next.Response.Output.Artifacts[0].Path)), []byte("later edit"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}
			result, err := project.InstallGenerated(ctx, root, next, func(context.Context) error { return nil })
			if !ctx.fired || err == nil || result.Installed {
				t.Fatalf("failure not observed: %#v, %v", result, err)
			}
			if failure == "cancel after backup" {
				current, _ := os.Stat(filepath.Join(root, "dataaccess"))
				if !errors.Is(err, context.Canceled) || errors.Is(err, project.ErrInstallationIndeterminate) || !os.SameFile(original, current) {
					t.Fatalf("old directory was not restored: %v", err)
				}
				if err := project.CheckGenerated(t.Context(), root, old); err != nil {
					t.Fatal(err)
				}
				assertNoStage(t, root)
				return
			}
			var uncertain *project.IndeterminateInstallation
			if !errors.As(err, &uncertain) || uncertain.Backup == "" {
				t.Fatalf("missing preserved backup diagnostic: %v", err)
			}
			backupRoot := filepath.Join(root, uncertain.Backup)
			current, _ := os.Stat(backupRoot)
			if !os.SameFile(original, current) {
				t.Fatal("old directory identity lost")
			}
			for _, artifact := range old.Response.Output.Artifacts {
				content, err := os.ReadFile(filepath.Join(backupRoot, filepath.FromSlash(strings.TrimPrefix(artifact.Path, "dataaccess/"))))
				if err != nil || string(content) != string(artifact.Bytes) {
					t.Fatalf("old artifact evidence lost: %s, %v", artifact.Path, err)
				}
			}
			if failure == "new destination" {
				content, _ := os.ReadFile(filepath.Join(root, "dataaccess", "sentinel"))
				if string(content) != "other writer" {
					t.Fatal("other writer's output overwritten")
				}
			} else {
				content, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(next.Response.Output.Artifacts[0].Path)))
				if string(content) != "later edit" {
					t.Fatal("postcommit edit overwritten")
				}
			}
			evidence := snapshotGenerated(t, root)
			if _, retryErr := project.InstallGenerated(t.Context(), root, next, func(context.Context) error { t.Fatal("pending backup reached recheck"); return nil }); !errors.Is(retryErr, project.ErrInstallationIndeterminate) {
				t.Fatalf("retry ignored pending backup: %v", retryErr)
			}
			if _, captureErr := project.CaptureGenerationInputs(t.Context(), root, project.SourceOptions{Offline: true}); !errors.Is(captureErr, project.ErrInstallationIndeterminate) {
				t.Fatalf("input capture ignored pending backup: %v", captureErr)
			}
			if !reflect.DeepEqual(evidence, snapshotGenerated(t, root)) {
				t.Fatal("retry changed preserved evidence")
			}
		})
	}
}

func TestGeneratedUpdateReplacesOwnedTreeAndRemovesObsoleteFiles(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("native installation requires Windows or Linux")
	}
	root, old := generatedFixture(t)
	writeGeneratedFixture(t, root, old)
	before, _ := os.Stat(filepath.Join(root, "dataaccess"))
	_ = os.SameFile(before, before)
	next := changedGeneratedPlan(t)
	if err := project.CheckGenerated(t.Context(), root, next); !errors.Is(err, project.ErrGeneratedDrift) {
		t.Fatalf("stale check = %v", err)
	}
	result, err := project.InstallGenerated(t.Context(), root, next, func(context.Context) error {
		return project.CheckGenerated(t.Context(), root, old)
	})
	if err != nil || !result.Installed || result.InputDigest != next.Request.InputDigest {
		t.Fatalf("update = %#v, %v", result, err)
	}
	after, _ := os.Stat(filepath.Join(root, "dataaccess"))
	if os.SameFile(before, after) {
		t.Fatal("update did not publish the staged tree")
	}
	if err := project.CheckGenerated(t.Context(), root, next); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "dataaccess/database.primary/queries/accounts.user/v1/read.sql")); !os.IsNotExist(err) {
		t.Fatal("obsolete owned query survived update")
	}
	assertNoStage(t, root)
	result, err = project.InstallGenerated(t.Context(), root, next, func(context.Context) error { return nil })
	if err != nil || result.Installed {
		t.Fatalf("repeated update wrote files: %#v, %v", result, err)
	}
}

func TestGeneratedUpdateFailurePreservesPreviousTree(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("native installation requires Windows or Linux")
	}
	next := changedGeneratedPlan(t)
	for _, failure := range []string{"recheck", "cancel", "old edit", "extra file", "stage edit"} {
		t.Run(failure, func(t *testing.T) {
			root, old := generatedFixture(t)
			writeGeneratedFixture(t, root, old)
			original, _ := os.Stat(filepath.Join(root, "dataaccess"))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var expected map[string]string
			result, err := project.InstallGenerated(ctx, root, next, func(context.Context) error {
				switch failure {
				case "recheck":
					expected = snapshotGenerated(t, filepath.Join(root, "dataaccess"))
					return project.ErrEmitInput
				case "cancel":
					cancel()
				case "old edit":
					if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(old.Response.Output.Artifacts[0].Path)), []byte("preserve user edit"), 0o644); err != nil {
						t.Fatal(err)
					}
				case "extra file":
					if err := os.WriteFile(filepath.Join(root, "dataaccess", "notes.txt"), []byte("preserve notes"), 0o644); err != nil {
						t.Fatal(err)
					}
				case "stage edit":
					stages, _ := filepath.Glob(filepath.Join(root, ".plystra-data-stage-*"))
					if len(stages) != 1 {
						t.Fatalf("stages = %v", stages)
					}
					if err := os.WriteFile(filepath.Join(stages[0], "unknown"), []byte("tamper"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				expected = snapshotGenerated(t, filepath.Join(root, "dataaccess"))
				return nil
			})
			current, _ := os.Stat(filepath.Join(root, "dataaccess"))
			if err == nil || result.Installed || !os.SameFile(original, current) || !reflect.DeepEqual(expected, snapshotGenerated(t, filepath.Join(root, "dataaccess"))) {
				t.Fatalf("failure %s changed previous tree: %#v, %v", failure, result, err)
			}
			assertNoStage(t, root)
		})
	}
}
