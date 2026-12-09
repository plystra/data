package project_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/plystra/data/project"
)

func TestGenerationInputsRejectChangedConfigurationModuleAndAssignments(t *testing.T) {
	t.Setenv("GOWORK", "off")
	for _, name := range []string{"plystra.yaml", "go.mod", "plystra.data.yaml"} {
		t.Run(name, func(t *testing.T) {
			root, plan := generatedFixture(t)
			for file, content := range map[string]string{
				"plystra.yaml": "resources: {}\n", "go.mod": "module example.com/app\ngo 1.26\n",
				"plystra.data.yaml": "data:\n  members: {}\n",
			} {
				if err := os.WriteFile(filepath.Join(root, file), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			options := project.SourceOptions{Offline: true}
			inputs, err := project.CaptureGenerationInputs(t.Context(), root, options)
			if err != nil {
				t.Fatal(err)
			}
			file, err := os.OpenFile(filepath.Join(root, name), os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.WriteString("\n# changed input\n"); err != nil {
				file.Close()
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			_, _, _, configured := emitInputs(t)
			if err := inputs.Recheck(t.Context(), root, options, configured, plan); !errors.Is(err, project.ErrEmitInput) {
				t.Fatalf("changed %s accepted: %v", name, err)
			}
		})
	}
}

func TestGenerationInputsRejectChangedInstalledOutput(t *testing.T) {
	t.Setenv("GOWORK", "off")
	for _, change := range []string{"artifact", "extra", "removed"} {
		t.Run(change, func(t *testing.T) {
			root, plan := generatedFixture(t)
			for file, content := range map[string]string{
				"plystra.yaml": "resources: {}\n", "go.mod": "module example.com/app\ngo 1.26\n",
				"plystra.data.yaml": "data:\n  members: {}\n",
			} {
				if err := os.WriteFile(filepath.Join(root, file), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			writeGeneratedFixture(t, root, plan)
			options := project.SourceOptions{Offline: true}
			inputs, err := project.CaptureGenerationInputs(t.Context(), root, options)
			if err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(root, filepath.FromSlash(plan.Response.Output.Artifacts[0].Path))
			switch change {
			case "artifact":
				err = os.WriteFile(name, []byte("changed"), 0o644)
			case "extra":
				err = os.WriteFile(filepath.Join(root, "dataaccess", "notes"), []byte("preserve"), 0o644)
			case "removed":
				err = os.Remove(name)
			}
			if err != nil {
				t.Fatal(err)
			}
			_, _, _, configured := emitInputs(t)
			if err := inputs.Recheck(t.Context(), root, options, configured, plan); !errors.Is(err, project.ErrEmitInput) {
				t.Fatalf("changed generated inputs accepted: %v", err)
			}
		})
	}
}
