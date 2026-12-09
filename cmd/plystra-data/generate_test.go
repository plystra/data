package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/plystra/data/project"
	"github.com/plystra/data/protocol"
	"golang.org/x/mod/module"
	modzip "golang.org/x/mod/zip"
)

func TestGenerateArgumentsAndCheckHelp(t *testing.T) {
	root := t.TempDir()
	for _, args := range [][]string{{"--unknown"}, {"--format", "yaml"}, {"extra"}, {"--project", root}, {"--check", "--project", root}} {
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"generate"}, args...), &stdout, &stderr); code != 2 || stdout.Len() != 0 || stderr.Len() == 0 {
			t.Fatalf("generate %v = %d, %q, %q", args, code, stdout.String(), stderr.String())
		}
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"generate", "--help"}, &stdout, &stderr); code != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), "generate [--check]") {
		t.Fatalf("generate help = %d, %q, %q", code, stdout.String(), stderr.String())
	}
}

func TestGenerateReportsIndeterminateInstallation(t *testing.T) {
	var stderr bytes.Buffer
	writeGenerateError(&project.IndeterminateInstallation{Stage: ".plystra-data-stage-evidence", Backup: ".plystra-data-stage-evidence-previous", Cause: project.ErrGeneratedPath}, &stderr)
	for _, want := range []string{"indeterminate", "preserve dataaccess and staging", ".plystra-data-stage-evidence", ".plystra-data-stage-evidence-previous", "no rollback claimed"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("missing %q in uncertain install diagnostic: %s", want, &stderr)
		}
	}
}

func TestPublicGenerateInstallsOrdinaryProviderAndChecksWithoutWrites(t *testing.T) {
	testPublicGenerate(t, "", false)
}

func testPublicGenerate(t *testing.T, coreCLI string, race bool) {
	t.Helper()
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("native installation acceptance requires Windows or Linux")
	}
	const version = "v0.0.0-first-install-test"
	moduleRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	proxy := filepath.Join(t.TempDir(), "proxy")
	versionRoot := filepath.Join(proxy, "github.com", "plystra", "data", "@v")
	goMod, err := os.ReadFile(filepath.Join(moduleRoot, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	writeAnalyzeFixture(t, filepath.Join(versionRoot, version+".mod"), goMod)
	writeAnalyzeFixture(t, filepath.Join(versionRoot, version+".info"), []byte(fmt.Sprintf("{\"Version\":%q,\"Time\":\"2026-10-25T00:00:00Z\"}\n", version)))
	archive, err := os.Create(filepath.Join(versionRoot, version+".zip"))
	if err != nil {
		t.Fatal(err)
	}
	if err := modzip.CreateFromDir(archive, module.Version{Path: "github.com/plystra/data", Version: version}, moduleRoot); err != nil {
		archive.Close()
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "project")
	writeAnalyzeFixture(t, filepath.Join(root, "go.mod"), []byte("module example.com/app\ngo 1.26\nrequire github.com/plystra/data "+version+"\n"))
	writeAnalyzeFixture(t, filepath.Join(root, "plystra.yaml"), []byte("resources:\n  instances:\n    access.generated:\n      use: example.com/app/dataaccess/database.primary/providers/accounts.user/v1.New\n    database.primary:\n      use: github.com/plystra/data/postgres.New\n"))
	writeAnalyzeFixture(t, filepath.Join(root, "plystra.data.yaml"), []byte("data:\n  members:\n    accounts.user/v1: {resource: database.primary, access: access.generated}\n"))
	contract := `package access
import "context"
//plystra:resource accounts.access/v1
type Resource interface { Read(context.Context, Request)([]Row,error) }
type Request struct{}
type Row struct{ID int64}
`
	model := `package model
import("example.com/app/access";"github.com/plystra/data/declaration")
//plystra:data accounts.user/v1
var Accounts=declaration.Member[access.Resource]{Namespace:"accounts",Tables:[]declaration.Table{{ID:"users",Columns:[]declaration.Column{{ID:"id",Type:"int64"}}}},Queries:[]declaration.Query{{ID:"read",Method:"Read",Cardinality:"many",Operation:"select",Table:declaration.Ref{Symbol:"users"},Projection:[]declaration.Projection{{Column:"id"}},Results:[]declaration.ResultField{{ID:"id",GoField:"ID",Source:"id",Type:"int64"}}}}}
func init(){panic("authored initialization must not execute")}
`
	initialMigration := `declaration.Migration{ID:"create-users",Version:1,
Snapshot:[]declaration.MigrationSchema{{Namespace:"accounts",Tables:[]declaration.Table{{ID:"users",Columns:[]declaration.Column{{ID:"id",Type:"int64"}}}}}},
Operations:[]declaration.MigrationOperation{{Kind:"create-table",Table:declaration.Ref{Symbol:"users"}}}}`
	model = strings.Replace(model, "Queries:[]declaration.Query", "Migrations:[]declaration.Migration{"+initialMigration+"},Queries:[]declaration.Query", 1)
	if coreCLI != "" {
		contract = strings.Replace(contract, "type Request struct{}", "type Request struct{After int64; Size int64; Skip int64}", 1)
		model = strings.Replace(model, `Table:declaration.Ref{Symbol:"users"},Projection:`, `Table:declaration.Ref{Symbol:"users"},Distinct:true,
Parameters:[]declaration.Parameter{{ID:"after",GoField:"After",Type:"int64"},{ID:"size",GoField:"Size",Type:"int64"},{ID:"skip",GoField:"Skip",Type:"int64"}},
Predicate:declaration.Predicate{Kind:"not",Items:[]declaration.Predicate{{Kind:"less-equal",Left:declaration.ColumnRef{Column:"id"},Value:declaration.Value{Set:true,Kind:"int64",Parameter:"after"}}}},
Ordering:[]declaration.Ordering{{Column:"id",Direction:"asc"}},LimitParameter:"size",OffsetParameter:"skip",Projection:`, 1)
	}
	writeAnalyzeFixture(t, filepath.Join(root, "access", "resource.go"), []byte(contract))
	writeAnalyzeFixture(t, filepath.Join(root, "model", "member.go"), []byte(model))
	writeAnalyzeFixture(t, filepath.Join(root, "model", "member_test.go"), []byte("package model\nfunc TestBusiness( {\n"))
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	bin := t.TempDir()
	binary := filepath.Join(bin, "plystra-data"+suffix)
	buildArgs := []string{"build", "-mod=readonly", "-buildvcs=false"}
	if race {
		buildArgs = append(buildArgs, "-race")
	}
	runAnalyzeGo(t, moduleRoot, 45*time.Second, append(buildArgs, "-o", binary, "./cmd/plystra-data")...)
	if coreCLI == "" {
		coreSource := filepath.Join(t.TempDir(), "main.go")
		writeAnalyzeFixture(t, coreSource, []byte(`package main
import("encoding/json";"fmt";"os";"strings")
func main(){
 if strings.Join(os.Args[1:]," ")!="inspect resources --configured --format json" || os.Getenv("PLYSTRA_ENV")!="" || os.Getenv("GOPROXY")!="off"{os.Exit(8)}
 var result map[string]any
 if json.Unmarshal([]byte(os.Getenv("INSTALL_CORE_RESULT")),&result)!=nil{os.Exit(9)}
 if _,err:=os.Stat("dataaccess");err==nil{
  instances:=result["payload"].(map[string]any)["instances"].([]any)
  access:=instances[0].(map[string]any)
  access["provider_visible"]=true;access["resource_id"]="accounts.access/v1"
 }
 encoded,err:=json.Marshal(result);if err!=nil{os.Exit(10)};fmt.Println(string(encoded))
}
`))
		runAnalyzeGo(t, moduleRoot, 45*time.Second, "build", "-buildvcs=false", "-o", filepath.Join(bin, "plystra"+suffix), coreSource)
	} else {
		coreInfo, err := os.Stat(coreCLI)
		if err != nil || !coreInfo.Mode().IsRegular() || !filepath.IsAbs(coreCLI) || filepath.Base(coreCLI) != "plystra"+suffix {
			t.Fatal("PLYSTRA_TEST_CORE_CLI must name an absolute regular plystra executable")
		}
		t.Setenv("PATH", filepath.Dir(coreCLI)+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	cache, err := exec.Command("go", "env", "GOMODCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	fileURL := func(name string) string {
		name = filepath.ToSlash(name)
		if runtime.GOOS == "windows" {
			name = "/" + name
		}
		return (&url.URL{Scheme: "file", Path: name}).String()
	}
	t.Setenv("GOENV", "off")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOMODCACHE", filepath.Join(t.TempDir(), "module-cache"))
	t.Setenv("GOPROXY", fileURL(proxy)+","+fileURL(filepath.Join(strings.TrimSpace(string(cache)), "cache", "download")))
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GONOPROXY", "none")
	runAnalyzeGo(t, root, 45*time.Second, "mod", "download", "all")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("PLYSTRA_ENV", "must-not-be-inherited")
	t.Setenv("INSTALL_CORE_RESULT", strings.Replace(coreResourceFixture, "example.com/app/dataaccess.New", "example.com/app/dataaccess/database.primary/providers/accounts.user/v1.New", 1))
	before := snapshotAnalyzeProject(t, root)
	beforeFiles := generationFileState(t, root, before)
	budget := 8 * time.Minute
	if coreCLI != "" {
		budget = 12 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	invoke := func(check bool) map[string]any {
		t.Helper()
		args := []string{"generate", "--project", root, "--format", "json", "--offline"}
		if check {
			args = append(args, "--check")
		}
		command := exec.CommandContext(ctx, binary, args...)
		var stdout, stderr bytes.Buffer
		command.Stdout, command.Stderr = &stdout, &stderr
		if err := command.Run(); err != nil || stderr.Len() != 0 {
			t.Fatalf("public generate check=%v: %v, %s, %s", check, err, &stdout, &stderr)
		}
		var result map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &result); err != nil || result["schema"] != "plystra.data-generation/v1" || result["check"] != check {
			t.Fatalf("invalid generation output: %s, %v", &stdout, err)
		}
		return result
	}
	result := invoke(false)
	if result["installed"] != true {
		t.Fatalf("first generation did not install: %#v", result)
	}
	installed := snapshotAnalyzeProject(t, root)
	for name, content := range before {
		if !bytes.Equal(installed[name], content) {
			t.Fatalf("authored file changed: %s", name)
		}
	}
	assertGenerationFileState(t, root, beforeFiles)
	installedFiles := generationFileState(t, root, installed)
	provider := "dataaccess/database.primary/providers/accounts.user/v1/provider.go"
	if !bytes.Contains(installed[provider], []byte("//plystra:implements-resource accounts.access/v1")) {
		t.Fatal("ordinary access provider was not installed")
	}
	if repeated := invoke(false); repeated["installed"] != false || repeated["input_digest"] != result["input_digest"] || !reflect.DeepEqual(installed, snapshotAnalyzeProject(t, root)) {
		t.Fatal("fresh migration replan changed its own output or input identity")
	}
	assertGenerationFileState(t, root, installedFiles)
	if coreCLI != "" {
		query := installed["dataaccess/database.primary/queries/accounts.user/v1/read.sql"]
		if !bytes.Contains(query, []byte(`SELECT DISTINCT "id"`)) || !bytes.Contains(query, []byte(`(NOT ("id" <= $1))`)) || !bytes.Contains(query, []byte(`ORDER BY "id" ASC LIMIT $2 OFFSET $3;`)) {
			t.Fatalf("public generation lost query intent: %s", query)
		}
		configured, err := inspectConfiguredResources(ctx, root, true)
		if err != nil {
			t.Fatal("real Core CLI did not discover the generated provider", err)
		}
		visible := 0
		for _, instance := range configured.Instances {
			if instance.Name == "access.generated" && instance.ProviderVisible && instance.ResourceID == "accounts.access/v1" {
				visible++
			}
			if instance.Name == "database.primary" && instance.ProviderVisible && instance.ResourceID == "data.database/v1" {
				visible++
			}
		}
		if visible != 2 {
			t.Fatalf("Core Resource visibility = %#v", configured.Instances)
		}
	}
	checked := invoke(true)
	if checked["installed"] != false || checked["input_digest"] != result["input_digest"] || !reflect.DeepEqual(installed, snapshotAnalyzeProject(t, root)) {
		t.Fatal("generated check changed files or drifted on its own provider visibility")
	}
	assertGenerationFileState(t, root, installedFiles)
	// Change current query/schema intent while preserving the initial migration.
	oldMigration := installed["dataaccess/database.primary/migrations/accounts.user/v1/create-users.sql"]
	updatedModel := strings.Replace(model, `ID:"read"`, `ID:"browse"`, 1)
	updatedModel = strings.Replace(updatedModel, `Columns:[]declaration.Column{{ID:"id",Type:"int64"}}`, `Columns:[]declaration.Column{{ID:"id",Type:"int64"},{ID:"label",Type:"string",Nullable:true}}`, 1)
	newMigration := `declaration.Migration{ID:"add-label",Version:2,Predecessors:[]declaration.Ref{{Symbol:"create-users"}},
Snapshot:[]declaration.MigrationSchema{{Namespace:"accounts",Tables:[]declaration.Table{{ID:"users",Columns:[]declaration.Column{{ID:"id",Type:"int64"}}}}}},
Operations:[]declaration.MigrationOperation{{Kind:"add-column",Table:declaration.Ref{Symbol:"users"},Column:declaration.Column{ID:"label",Type:"string",Nullable:true}}}}`
	updatedModel = strings.Replace(updatedModel, "Migrations:[]declaration.Migration{"+initialMigration+"}", "Migrations:[]declaration.Migration{"+initialMigration+","+newMigration+"}", 1)
	writeAnalyzeFixture(t, filepath.Join(root, "model", "member.go"), []byte(updatedModel))
	updateBefore := snapshotAnalyzeProject(t, root)
	updateFiles := generationFileState(t, root, updateBefore)
	command := exec.CommandContext(ctx, binary, "generate", "--project", root, "--offline", "--check")
	var staleOut, staleErr bytes.Buffer
	command.Stdout, command.Stderr = &staleOut, &staleErr
	exit, ok := command.Run().(*exec.ExitError)
	if !ok || exit.ExitCode() != 2 || staleOut.Len() != 0 || !strings.Contains(staleErr.String(), project.ErrGeneratedDrift.Error()) || !reflect.DeepEqual(updateBefore, snapshotAnalyzeProject(t, root)) {
		t.Fatalf("stale check did not preserve output: %s, %s", &staleOut, &staleErr)
	}
	assertGenerationFileState(t, root, updateFiles)
	updated := invoke(false)
	if updated["installed"] != true || updated["input_digest"] == result["input_digest"] {
		t.Fatalf("source update was not installed: %#v", updated)
	}
	updatedFiles := snapshotAnalyzeProject(t, root)
	if !bytes.Equal(updatedFiles["dataaccess/database.primary/migrations/accounts.user/v1/create-users.sql"], oldMigration) || len(updatedFiles["dataaccess/database.primary/migrations/accounts.user/v1/add-label.sql"]) == 0 || len(updatedFiles["dataaccess/database.primary/queries/accounts.user/v1/browse.sql"]) == 0 || len(updatedFiles["dataaccess/database.primary/queries/accounts.user/v1/read.sql"]) != 0 {
		t.Fatal("update lost migration history, new output, or obsolete cleanup")
	}
	manifestPath := "dataaccess/database.primary/manifest.json"
	oldManifest, oldErr := protocol.ParseInstanceManifest(installed[manifestPath])
	newManifest, newErr := protocol.ParseInstanceManifest(updatedFiles[manifestPath])
	if oldErr != nil || newErr != nil {
		t.Fatalf("migration manifest decode: %v, %v", oldErr, newErr)
	}
	var oldDefinition, newDefinition any
	for _, item := range oldManifest.Artifacts {
		if item.Migration != nil {
			oldDefinition = item.Migration
		}
	}
	for _, item := range newManifest.Artifacts {
		if item.Migration != nil && item.Migration.Identity.Name == "create-users" {
			newDefinition = item.Migration
		}
	}
	if oldDefinition == nil || !reflect.DeepEqual(oldDefinition, newDefinition) {
		t.Fatal("original migration definition was relabeled")
	}
	for _, check := range []bool{true, false} {
		if repeated := invoke(check); repeated["installed"] != false || repeated["input_digest"] != updated["input_digest"] || !reflect.DeepEqual(updatedFiles, snapshotAnalyzeProject(t, root)) {
			t.Fatal("updated output did not reach stable replan identity")
		}
	}
	// Compile the actual installed provider; never execute application tests.
	runAnalyzeGo(t, root, 45*time.Second, append(buildArgs, "./dataaccess/...")...)
	if !reflect.DeepEqual(updatedFiles, snapshotAnalyzeProject(t, root)) {
		t.Fatal("provider build changed Project files")
	}
	if coreCLI != "" {
		writeAnalyzeFixture(t, filepath.Join(root, "dataaccess", "extra.txt"), []byte("unowned output\n"))
		drift := snapshotAnalyzeProject(t, root)
		driftFiles := generationFileState(t, root, drift)
		for _, check := range []bool{true, false} {
			args := []string{"generate", "--project", root, "--offline"}
			if check {
				args = append(args, "--check")
			}
			command := exec.CommandContext(ctx, binary, args...)
			var stdout, stderr bytes.Buffer
			command.Stdout, command.Stderr = &stdout, &stderr
			exit, ok := command.Run().(*exec.ExitError)
			if !ok || exit.ExitCode() != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), project.ErrGeneratedDrift.Error()) || !reflect.DeepEqual(drift, snapshotAnalyzeProject(t, root)) {
				t.Fatalf("public drift check=%t did not refuse without writes: %s, %s", check, &stdout, &stderr)
			}
			assertGenerationFileState(t, root, driftFiles)
		}
	}
}

func TestGenerationFileStateRetainsReplacedFileIdentity(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "same.txt")
	content := []byte("unchanged bytes\n")
	writeAnalyzeFixture(t, path, content)
	before := generationFileState(t, root, map[string][]byte{"same.txt": content})["same.txt"]
	if err := os.Rename(path, filepath.Join(root, "previous.txt")); err != nil {
		t.Fatal(err)
	}
	writeAnalyzeFixture(t, path, content)
	if err := os.Chmod(path, before.Mode()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, err := os.Lstat(path)
	if err != nil || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) || os.SameFile(before, after) {
		t.Fatalf("same-content replacement was not distinguished from the original: %v", err)
	}
}

func generationFileState(t *testing.T, root string, contents map[string][]byte) map[string]os.FileInfo {
	t.Helper()
	state := make(map[string]os.FileInfo, len(contents))
	for name := range contents {
		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil || !info.Mode().IsRegular() {
			t.Fatalf("cannot record regular Project file %s: %v", name, err)
		}
		// Populate Windows' lazily loaded file ID before invoking the command.
		if !os.SameFile(info, info) {
			t.Fatalf("cannot record Project file identity: %s", name)
		}
		state[name] = info
	}
	return state
}

func assertGenerationFileState(t *testing.T, root string, before map[string]os.FileInfo) {
	t.Helper()
	for name, original := range before {
		current, err := os.Lstat(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil || !os.SameFile(original, current) || original.Mode() != current.Mode() || !original.ModTime().Equal(current.ModTime()) {
			t.Fatalf("Project file identity, mode or modification time changed: %s (%v)", name, err)
		}
	}
}
