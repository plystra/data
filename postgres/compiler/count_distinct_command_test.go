package compiler_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/plystra/data/protocol"
)

func TestCountDistinctCompilerCommand(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	binary := filepath.Join(t.TempDir(), "plystra-data-compiler")
	if filepath.Separator == '\\' {
		binary += ".exe"
	}
	build := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-buildvcs=false", "-o", binary, "../../cmd/plystra-data-compiler")
	build.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOSUMDB=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build compiler command: %v, %s", err, output)
	}
	invoke := func(request, response any) {
		t.Helper()
		var input, stdout, stderr bytes.Buffer
		if err := protocol.WriteFrame(&input, request); err != nil {
			t.Fatal(err)
		}
		command := exec.CommandContext(ctx, binary)
		command.Stdin, command.Stdout, command.Stderr = &input, &stdout, &stderr
		if err := command.Run(); err != nil || stderr.Len() != 0 {
			t.Fatalf("compiler command: %v, %s", err, &stderr)
		}
		if err := protocol.ReadFrame(&stdout, response); err != nil || stdout.Len() != 0 {
			t.Fatalf("compiler response: %v, remaining %d", err, stdout.Len())
		}
	}
	for _, test := range []struct{ name, from, to string }{
		{"valid", "", ""},
		{"star", `Distinct: true, Column: "id"`, `Distinct: true`},
		{"non-bool", `Distinct: true`, `Distinct: 1`},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, request, _ := analyzeCountDistinct(t, test.from, test.to)
			var analyzed protocol.AnalyzeResponse
			invoke(request, &analyzed)
			if err := protocol.ValidateAnalyzeResponse(request, analyzed); err != nil {
				t.Fatal(err)
			}
			if test.from != "" {
				if analyzed.Status != protocol.StatusRejected || analyzed.Output.Valid {
					t.Fatal("compiler command accepted malformed COUNT DISTINCT")
				}
				return
			}
			if analyzed.Status != protocol.StatusSucceeded {
				t.Fatal(analyzed.Diagnostics)
			}
			emit := countDistinctEmitRequest(t, request, analyzed)
			var emitted protocol.EmitResponse
			invoke(emit, &emitted)
			if err := protocol.ValidateEmitResponse(emit, emitted); err != nil || emitted.Status != protocol.StatusSucceeded || len(emitted.Output.Artifacts) == 0 {
				t.Fatalf("compiler command emit: %#v, %v", emitted.Diagnostics, err)
			}
		})
	}
}
