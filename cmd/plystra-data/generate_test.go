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
	writeGenerateError(&project.IndeterminateInstallation{Stage: ".plystra-data-stage-evidence", Cause: project.ErrGeneratedPath}, &stderr)
	for _, want := range []string{"indeterminate", "preserve dataaccess and staging", ".plystra-data-stage-evidence", "no rollback claimed"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("missing %q in uncertain install diagnostic: %s", want, &stderr)
		}
	}
}

func TestPublicGenerateInstallsOrdinaryProviderAndChecksWithoutWrites(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		return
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
	writeAnalyzeFixture(t, filepath.Join(root, "access", "resource.go"), []byte(`package access
import "context"
//plystra:resource accounts.access/v1
type Resource interface { Read(context.Context, Request)([]Row,error) }
type Request struct{}
type Row struct{ID int64}
`))
	writeAnalyzeFixture(t, filepath.Join(root, "model", "member.go"), []byte(`package model
import("example.com/app/access";"github.com/plystra/data/declaration")
//plystra:data accounts.user/v1
var Accounts=declaration.Member[access.Resource]{Namespace:"accounts",Tables:[]declaration.Table{{ID:"users",Columns:[]declaration.Column{{ID:"id",Type:"int64"}}}},Queries:[]declaration.Query{{ID:"read",Method:"Read",Cardinality:"many",Operation:"select",Table:declaration.Ref{Symbol:"users"},Projection:[]declaration.Projection{{Column:"id"}},Results:[]declaration.ResultField{{ID:"id",GoField:"ID",Source:"id",Type:"int64"}}}}}
func init(){panic("authored initialization must not execute")}
`))
	writeAnalyzeFixture(t, filepath.Join(root, "model", "member_test.go"), []byte("package model\nfunc TestBusiness( {\n"))
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	bin := t.TempDir()
	binary := filepath.Join(bin, "plystra-data"+suffix)
	runAnalyzeGo(t, moduleRoot, 45*time.Second, "build", "-mod=readonly", "-buildvcs=false", "-o", binary, "./cmd/plystra-data")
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
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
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
	provider := "dataaccess/database.primary/providers/accounts.user/v1/provider.go"
	if !bytes.Contains(installed[provider], []byte("//plystra:implements-resource accounts.access/v1")) {
		t.Fatal("ordinary access provider was not installed")
	}
	checked := invoke(true)
	if checked["installed"] != false || checked["input_digest"] != result["input_digest"] || !reflect.DeepEqual(installed, snapshotAnalyzeProject(t, root)) {
		t.Fatal("generated check changed files or drifted on its own provider visibility")
	}
	// Compile the actual installed provider; never execute application tests.
	runAnalyzeGo(t, root, 45*time.Second, "build", "-mod=readonly", "-buildvcs=false", "./dataaccess/...")
	if !reflect.DeepEqual(installed, snapshotAnalyzeProject(t, root)) {
		t.Fatal("provider build changed Project files")
	}
}
