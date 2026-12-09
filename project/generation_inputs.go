package project

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"

	"github.com/plystra/data/compilerselection"
	"github.com/plystra/data/protocol"
	"golang.org/x/mod/modfile"
)

// GenerationInputs retains configuration bytes only for comparison in memory.
// Runtime configuration and Secret values never enter an artifact or digest.
type GenerationInputs struct {
	identity      fs.FileInfo
	configuration []byte
	assignments   []byte
	modules       moduleInputs
	generated     []protocol.StagedArtifact
}

func CaptureGenerationInputs(ctx context.Context, projectRoot string, options SourceOptions) (GenerationInputs, error) {
	root, err := openGenerationRoot(projectRoot)
	if err != nil {
		return GenerationInputs{}, err
	}
	defer root.Close()
	generated, err := readInstalledGeneration(ctx, root)
	if err != nil {
		return GenerationInputs{}, err
	}
	info, err := root.Lstat("plystra.yaml")
	if err != nil {
		return GenerationInputs{}, ErrEmitInput
	}
	configuration, err := readGeneratedFile(root, "plystra.yaml", info, maxGoOutput)
	if err != nil {
		return GenerationInputs{}, err
	}
	identity, err := root.Stat(".")
	if err != nil {
		return GenerationInputs{}, err
	}
	modules, err := snapshotModuleInputs(ctx, projectRoot, sourceGoEnvironment(options.Offline))
	if err != nil {
		return GenerationInputs{}, err
	}
	assignments, err := readSourceFile(filepath.Join(projectRoot, "plystra.data.yaml"), MaxAssignmentDocumentBytes)
	return GenerationInputs{identity: identity, configuration: configuration, modules: modules, assignments: assignments, generated: generated}, err
}

// Recheck reconstructs the request from current verified inputs and accepted
// analysis. A changed helper, type export, build context, assignment or compiler
// cannot preserve the original frozen input identity.
func (inputs GenerationInputs) Recheck(ctx context.Context, projectRoot string, options SourceOptions, configured ConfiguredResources, plan EmitPlan) error {
	if inputs.identity == nil || validateInstallPlan(plan) != nil {
		return ErrEmitInput
	}
	root, err := openGenerationRoot(projectRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	generated, err := readInstalledGeneration(ctx, root)
	if err != nil || !reflect.DeepEqual(generated, inputs.generated) || preserveMigrations(generated, plan.Response.Output.Artifacts) != nil {
		return ErrEmitInput
	}
	identity, err := root.Stat(".")
	if err != nil || !os.SameFile(identity, inputs.identity) {
		return ErrEmitInput
	}
	info, err := root.Lstat("plystra.yaml")
	if err != nil {
		return ErrEmitInput
	}
	configuration, err := readGeneratedFile(root, "plystra.yaml", info, maxGoOutput)
	if err != nil || !bytes.Equal(configuration, inputs.configuration) {
		return ErrEmitInput
	}
	before, err := snapshotModuleInputs(ctx, projectRoot, sourceGoEnvironment(options.Offline))
	if err != nil || !reflect.DeepEqual(before, inputs.modules) {
		return ErrEmitInput
	}
	module, err := modfile.Parse("go.mod", before.GoMod, nil)
	if err != nil || module.Module == nil {
		return ErrEmitInput
	}
	assignmentsBytes, err := readSourceFile(filepath.Join(projectRoot, "plystra.data.yaml"), MaxAssignmentDocumentBytes)
	if err != nil || !bytes.Equal(assignmentsBytes, inputs.assignments) {
		return ErrEmitInput
	}
	assignments, err := ParseAssignments(assignmentsBytes)
	if err != nil {
		return err
	}
	selection, err := compilerselection.Resolve(ctx, projectRoot, compilerselection.Options{Offline: options.Offline})
	if err != nil {
		return err
	}
	compiler := protocol.CompilerIdentity{
		ModulePath: protocol.ModulePath, ModuleVersion: selection.ModuleVersion, ModuleChecksum: selection.ModuleChecksum,
		ManifestDigest: selection.ManifestDigest, CommandImportPath: selection.Manifest.CommandImportPath,
		AnalyzeProtocol: selection.Manifest.AnalyzeProtocol, EmitProtocol: selection.Manifest.EmitProtocol,
		DeclarationLanguage: selection.Manifest.DeclarationLanguage, GoToolchain: selection.GoToolchain,
	}
	if compiler != plan.Request.Compiler {
		return ErrEmitInput
	}
	private, err := os.MkdirTemp("", "plystra-data-recheck-")
	if err != nil {
		return ErrSourceInventory
	}
	defer os.RemoveAll(private)
	staged, err := StageAnalyzeInput(ctx, projectRoot, filepath.Join(private, "snapshot"), options)
	if err != nil {
		return err
	}
	if staged.GoToolchain != compiler.GoToolchain {
		return ErrEmitInput
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return ErrEmitInput
	}
	analysis := protocol.AnalyzeRequest{Schema: protocol.AnalyzeSchema, Phase: protocol.AnalyzePhase, RequestID: hex.EncodeToString(nonce[:]),
		Compiler: compiler, Build: staged.Build, Limits: staged.Manifest.Limits, Snapshot: staged.Manifest}
	analysis.InputDigest, err = protocol.AnalyzeInputDigest(analysis.Snapshot, analysis.Build)
	if err != nil {
		return ErrEmitInput
	}
	response := protocol.AnalyzeResponse{Schema: protocol.AnalyzeSchema, Phase: protocol.AnalyzePhase, RequestID: analysis.RequestID,
		InputDigest: analysis.InputDigest, Status: protocol.StatusSucceeded, Output: plan.Request.Analyze, OutputDigest: plan.Request.AnalyzeDigest}
	current, err := PrepareEmitRequest(module.Module.Mod.Path, analysis, response, assignments, configured)
	if err != nil || bindMigrationHistory(&current, plan.Response.Output.Artifacts) != nil || current.InputDigest != plan.Request.InputDigest {
		return ErrEmitInput
	}
	if err := os.RemoveAll(private); err != nil {
		return ErrGeneratedPath
	}
	configurationAfter, err := root.Lstat("plystra.yaml")
	if err != nil {
		return ErrEmitInput
	}
	afterBytes, err := readGeneratedFile(root, "plystra.yaml", configurationAfter, maxGoOutput)
	if err != nil || !bytes.Equal(afterBytes, inputs.configuration) {
		return ErrEmitInput
	}
	afterModules, err := snapshotModuleInputs(ctx, projectRoot, sourceGoEnvironment(options.Offline))
	afterAssignments, assignmentErr := readSourceFile(filepath.Join(projectRoot, "plystra.data.yaml"), MaxAssignmentDocumentBytes)
	if err != nil || assignmentErr != nil || !reflect.DeepEqual(afterModules, inputs.modules) || !bytes.Equal(afterAssignments, inputs.assignments) {
		return ErrEmitInput
	}
	return checkRootIdentity(root)
}
