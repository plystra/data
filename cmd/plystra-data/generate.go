package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"syscall"
	"time"

	"github.com/plystra/data/project"
	"github.com/plystra/data/protocol"
)

func runGenerate(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("generate", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	projectDir := flags.String("project", ".", "Project directory")
	format := flags.String("format", "text", "text or json")
	offline := flags.Bool("offline", false, "use only cached modules and toolchains")
	check := flags.Bool("check", false, "check generated drift without changing Project files")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			usage(stdout)
			return 0
		}
		fmt.Fprintln(stderr, "plystra-data: invalid generate arguments")
		return 2
	}
	if flags.NArg() != 0 || (*format != "text" && *format != "json") {
		fmt.Fprintln(stderr, "plystra-data: expected --format text or json and no positional arguments")
		return 2
	}
	root, err := filepath.Abs(*projectDir)
	if err != nil {
		fmt.Fprintln(stderr, "plystra-data: invalid Project directory")
		return 2
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		fmt.Fprintln(stderr, "plystra-data: Project directory is unavailable")
		return 2
	}
	if _, _, err := loadAssignments(root); err != nil {
		fmt.Fprintln(stderr, "plystra-data: "+err.Error())
		return 2
	}
	signaled, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(signaled, 8*time.Minute)
	defer cancel()
	options := project.SourceOptions{Offline: *offline}
	inputs, err := project.CaptureGenerationInputs(ctx, root, options)
	if err != nil {
		writeGenerateError(err, stderr)
		return 2
	}
	configured, err := inspectConfiguredResources(ctx, root, *offline)
	if err != nil {
		fmt.Fprintln(stderr, "plystra-data: compatible Core CLI Resource inspection is unavailable")
		return 2
	}
	resourceInputs, err := project.GenerationResourceInputs(configured)
	if err != nil {
		writeGenerateError(err, stderr)
		return 2
	}
	plan, err := project.PlanCurrentProject(ctx, root, options, resourceInputs)
	if err != nil {
		writeGenerateError(err, stderr)
		return 2
	}
	if plan.Response.Status != protocol.StatusSucceeded {
		for _, diagnostic := range plan.Response.Diagnostics {
			fmt.Fprintf(stderr, "%s: %s\n", diagnostic.Code, diagnostic.Message)
		}
		return 2
	}
	recheck := func(ctx context.Context) error {
		current, err := inspectConfiguredResources(ctx, root, *offline)
		if err != nil || !reflect.DeepEqual(configured, current) {
			return project.ErrEmitInput
		}
		return inputs.Recheck(ctx, root, options, resourceInputs, plan)
	}
	var result project.GenerationResult
	if *check {
		if err := recheck(ctx); err != nil {
			writeGenerateError(err, stderr)
			return 2
		}
		if err := project.CheckGenerated(ctx, root, plan); err != nil {
			writeGenerateError(err, stderr)
			return 2
		}
		result = project.GenerationResult{Artifacts: len(plan.Response.Output.Artifacts), InputDigest: plan.Request.InputDigest, OutputDigest: plan.Response.OutputDigest}
	} else {
		result, err = project.InstallGenerated(ctx, root, plan, recheck)
		if err != nil {
			writeGenerateError(err, stderr)
			return 2
		}
	}
	if *format == "json" {
		err = json.NewEncoder(stdout).Encode(struct {
			Schema string `json:"schema"`
			Check  bool   `json:"check"`
			project.GenerationResult
		}{"plystra.data-generation/v1", *check, result})
	} else {
		action := "Verified identical"
		if *check {
			action = "Checked"
		} else if result.Installed {
			action = "Installed"
		}
		_, err = fmt.Fprintf(stdout, "%s %d Data artifacts in dataaccess/.\n", action, result.Artifacts)
	}
	if err != nil {
		fmt.Fprintln(stderr, "plystra-data: cannot write generation result")
		return 1
	}
	return 0
}

func writeGenerateError(err error, output io.Writer) {
	var rejected *project.EmitAnalysisError
	if errors.As(err, &rejected) {
		for _, diagnostic := range rejected.Diagnostics {
			fmt.Fprintf(output, "%s: %s\n", diagnostic.Code, diagnostic.Message)
		}
		return
	}
	if errors.Is(err, project.ErrInstallationIndeterminate) || errors.Is(err, project.ErrGeneratedDrift) || errors.Is(err, project.ErrGeneratedPath) || errors.Is(err, project.ErrAtomicInstall) ||
		errors.Is(err, project.ErrEmitInput) || errors.Is(err, project.ErrInvalidActivation) || errors.Is(err, project.ErrDatabaseSelection) ||
		errors.Is(err, project.ErrInvalidAssignments) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		fmt.Fprintln(output, "plystra-data: "+err.Error())
		return
	}
	writeAnalyzeError(err, output)
}
