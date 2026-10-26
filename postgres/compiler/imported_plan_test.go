package compiler_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/plystra/data/analyzer"
	"github.com/plystra/data/database"
	"github.com/plystra/data/declaration"
	"github.com/plystra/data/postgres/compiler"
	"github.com/plystra/data/project"
	"github.com/plystra/data/protocol"
)

func TestGeneratedImportedPlanBuildsFromSource(t *testing.T) {
	directory, analysis, response := analyzeImportedPlan(t, "", "", "")
	checkImportedPlanMethodFacts(t, analysis, response)
	request := importedPlanEmitRequest(t, analysis, response)
	emitted := emitAggregateAccess(t, request)
	var repeated protocol.EmitResponse
	aggregateFrame(t, request, &repeated)
	if !reflect.DeepEqual(emitted, repeated) {
		t.Fatal("imported plan emission is not deterministic")
	}
	writeImportedPlanArtifacts(t, directory, emitted)
	runAccessFixture(t, directory, "build", "-mod=mod", "./dataaccess/...")
	var planFound bool
	for _, artifact := range emitted.Output.Artifacts {
		if artifact.Plan == nil {
			continue
		}
		planFound = true
		statements := artifact.Plan.Statements
		if len(statements) != 4 || statements[0].QueryMember != "" || statements[1].QueryMember != "sessions.member/v1" || statements[1].Query != "create" || statements[2].QueryMember != "" || statements[3].QueryMember != "" || statements[3].Query != "record-operation" {
			t.Fatalf("plan lost exact query ownership: %#v", statements)
		}
	}
	if !planFound {
		t.Fatal("no imported plan artifact")
	}
	// Rehash altered metadata, artifact bytes and manifest together so only
	// replay against the accepted declaration can reject the changed owner.
	wire, err := json.Marshal(emitted)
	if err != nil {
		t.Fatal(err)
	}
	for _, owner := range []string{"", "accounts.member/v1", "missing.member/v1"} {
		var changed protocol.EmitResponse
		if err := json.Unmarshal(wire, &changed); err != nil {
			t.Fatal(err)
		}
		var path, digest string
		var metadata []byte
		for i := range changed.Output.Artifacts {
			if plan := changed.Output.Artifacts[i].Plan; plan != nil {
				plan.Statements[1].QueryMember = owner
				artifact := &changed.Output.Artifacts[i]
				metadata, err = json.Marshal(plan)
				if err != nil {
					t.Fatal(err)
				}
				artifact.Bytes = metadata
				artifact.Digest = compiler.DigestSQL(string(metadata))
				path, digest = artifact.Path, artifact.Digest
			}
		}
		for i := range changed.Output.Artifacts {
			artifact := &changed.Output.Artifacts[i]
			if !strings.HasSuffix(artifact.Path, "/manifest.json") {
				continue
			}
			var manifest map[string]json.RawMessage
			if err := json.Unmarshal(artifact.Bytes, &manifest); err != nil {
				t.Fatal(err)
			}
			var entries []map[string]json.RawMessage
			if err := json.Unmarshal(manifest["artifacts"], &entries); err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				var entryPath string
				if err := json.Unmarshal(entry["path"], &entryPath); err != nil {
					t.Fatal(err)
				}
				if entryPath == path {
					entry["digest"], _ = json.Marshal(digest)
					entry["plan"] = metadata
				}
			}
			manifest["artifacts"], err = json.Marshal(entries)
			if err != nil {
				t.Fatal(err)
			}
			artifact.Bytes, err = json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}
			artifact.Digest = compiler.DigestSQL(string(artifact.Bytes))
		}
		payload, err := json.Marshal(changed.Output.Artifacts)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(append([]byte("plystra.data.emit-output/v1\x00"), payload...))
		changed.OutputDigest = "sha256:" + hex.EncodeToString(sum[:])
		if err := protocol.ValidateEmitResponse(request, changed); err == nil {
			t.Fatalf("changed query owner %q accepted", owner)
		}
	}
	assignments, configured := importedPlanAssignments()
	assignments[1].Resource = "database.other"
	if rejected, err := project.PrepareEmitRequest("example.com/importedplan", analysis, response, assignments, configured); !errors.Is(err, project.ErrInvalidActivation) || rejected.Schema != "" {
		t.Fatalf("cross-Resource imported plan accepted: %#v, %v", rejected, err)
	}
	assignments, configured = importedPlanAssignments()
	if rejected, err := project.PrepareEmitRequest("example.com/importedplan", analysis, response, assignments[:1], configured); !errors.Is(err, project.ErrInvalidActivation) || rejected.Schema != "" {
		t.Fatalf("inactive query member accepted: %#v, %v", rejected, err)
	}
	checkResolvedImportedPlan(t, response.Output.Roots)
}

func checkImportedPlanMethodFacts(t *testing.T, request protocol.AnalyzeRequest, response protocol.AnalyzeResponse) {
	t.Helper()
	found := false
	for _, root := range response.Output.Roots {
		if root.MemberID == "accounts.member/v1" {
			found = true
			want := []analyzer.PlanMethod{{Name: "Register", RequestPackage: "example.com/importedplan/contract", RequestType: "Request", ResultPackage: "example.com/importedplan/contract", ResultType: "Result"}}
			if !reflect.DeepEqual(root.PlanMethods, want) {
				t.Fatalf("deferred plan lost exact method identities: %#v", root.PlanMethods)
			}
		}
	}
	if !found {
		t.Fatal("no callable plan root")
	}
	wire, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	for _, missing := range []bool{true, false} {
		var changed protocol.AnalyzeResponse
		if err := json.Unmarshal(wire, &changed); err != nil {
			t.Fatal(err)
		}
		for i := range changed.Output.Roots {
			root := &changed.Output.Roots[i]
			if root.MemberID != "accounts.member/v1" {
				continue
			}
			if missing {
				root.PlanMethods = nil
			} else {
				root.PlanMethods[0].ResultPackage = "example.com/importedplan/sessions"
				root.PlanMethods[0].ResultType = "Row"
			}
		}
		changed.OutputDigest, err = analyzer.ResultDigest(changed.Output.Roots, changed.Diagnostics, changed.Truncated)
		if err != nil {
			t.Fatal(err)
		}
		changed.Output.Digest = changed.OutputDigest
		if err := protocol.ValidateAnalyzeResponse(request, changed); err == nil {
			t.Fatal("rehashing changed deferred method facts bypassed source validation")
		}
		assignments, configured := importedPlanAssignments()
		if emit, err := project.PrepareEmitRequest("example.com/importedplan", request, changed, assignments, configured); err == nil || emit.Schema != "" {
			t.Fatalf("changed deferred facts prepared emission: %#v, %v", emit, err)
		}
	}
}

func TestGeneratedImportedPlanRejectsInvalidSource(t *testing.T) {
	for _, test := range []struct {
		name, file, from, to string
		code                 analyzer.DiagnosticCode
	}{
		{"result scalar", "contract.go.txt", "SessionID string\n\tAccountNote", "SessionID int64\n\tAccountNote", analyzer.CodeAccessContractMismatch},
		{"nullable result", "contract.go.txt", "SessionNote *[]byte", "SessionNote []byte", analyzer.CodeAccessContractMismatch},
		{"missing query", "members.go.txt", `Member: "sessions.member/v1", Symbol: "create"`, `Member: "sessions.member/v1", Symbol: "missing"`, analyzer.CodeUnresolvedReference},
		{"wrong kind", "members.go.txt", `Member: "sessions.member/v1", Symbol: "create"`, `Member: "sessions.member/v1", Symbol: "records"`, analyzer.CodeReferenceKindMismatch},
		{"missing binding", "members.go.txt", `{Parameter: "account", FromStatement: "account", FromResult: "id"}`, ``, analyzer.CodeInvalidRootShape},
		{"missing operation binding", "members.go.txt", `{Parameter: "key", FromParameter: "operation"}`, ``, analyzer.CodeInvalidRootShape},
		{"wrong target type", "members.go.txt", `{Parameter: "account", FromStatement: "account", FromResult: "id"}`, `{Parameter: "account", FromParameter: "session"}`, analyzer.CodeUnresolvedReference},
		{"nullable earlier result", "members.go.txt", `{Parameter: "session", FromStatement: "session", FromResult: "id"}`, `{Parameter: "session", FromStatement: "session", FromResult: "note"}`, analyzer.CodeUnresolvedReference},
		{"missing output", "members.go.txt", `{Statement: "session", Result: "id", GoField: "SessionID"}`, `{Statement: "session", Result: "missing", GoField: "SessionID"}`, analyzer.CodeUnresolvedReference},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, analysis, response := analyzeImportedPlan(t, test.file, test.from, test.to)
			if response.Status != protocol.StatusRejected {
				t.Fatal("invalid imported plan source accepted")
			}
			found := false
			for _, diagnostic := range response.Diagnostics {
				found = found || diagnostic.Code == test.code
			}
			if !found {
				t.Fatalf("expected %s: %#v", test.code, response.Diagnostics)
			}
			for _, root := range response.Output.Roots {
				if root.MemberID == "accounts.member/v1" {
					t.Fatal("invalid callable member retained incomplete method facts")
				}
			}
			assignments, configured := importedPlanAssignments()
			emit, err := project.PrepareEmitRequest("example.com/importedplan", analysis, response, assignments, configured)
			var rejected *project.EmitAnalysisError
			if !errors.As(err, &rejected) || emit.Schema != "" {
				t.Fatalf("invalid source prepared emission: %#v, %v", emit, err)
			}
		})
	}
}

func TestCompileImportedPlansSupportsAllQueryOperations(t *testing.T) {
	for _, operation := range []declaration.OperationKind{declaration.OperationSelect, declaration.OperationInsert, declaration.OperationUpdate, declaration.OperationDelete} {
		t.Run(string(operation), func(t *testing.T) {
			query := declaration.Query{ID: "operation", Operation: operation, Table: declaration.Ref{Symbol: "records"},
				Parameters: []declaration.Parameter{{ID: "id", Type: declaration.TypeInt64}},
				Results:    []declaration.ResultField{{ID: "id", Source: "id", Type: declaration.TypeInt64}},
			}
			if operation != declaration.OperationInsert {
				query.Predicate = declaration.Predicate{Kind: declaration.PredicateEqual, Left: declaration.ColumnRef{Column: "id"}, Value: declaration.Value{Set: true, Kind: declaration.TypeInt64, Parameter: "id"}}
			}
			if operation == declaration.OperationInsert {
				query.Assignments = []declaration.Assignment{{Column: "id", Value: declaration.Value{Set: true, Kind: declaration.TypeInt64, Parameter: "id"}}}
			} else if operation == declaration.OperationUpdate {
				query.Assignments = []declaration.Assignment{{Column: "id", Value: declaration.Int64(9)}}
			}
			statement := declaration.PlanStatement{ID: "run", Query: declaration.Ref{Member: "foreign.member/v1", Symbol: query.ID}, Cardinality: declaration.CardinalityExactlyOne,
				Bindings: []declaration.PlanBinding{{Parameter: "id", FromParameter: "id"}},
			}
			if operation == declaration.OperationSelect {
				query.Projection = []declaration.Projection{{Column: "id"}}
			} else {
				query.Returning = []declaration.Projection{{Column: "id"}}
				statement.Affected = declaration.AffectedRows{Set: true, Min: 1, Max: 1}
			}
			members := []compiler.SchemaMember{
				{MemberID: "owner.member/v1", Resource: "database.primary", Model: declaration.Model{Namespace: "owner", Imports: []string{"foreign.member/v1"},
					Plans: []declaration.Plan{{ID: "run", Parameters: []declaration.Parameter{{ID: "id", Type: declaration.TypeInt64}}, Statements: []declaration.PlanStatement{statement}}},
				}},
				{MemberID: "foreign.member/v1", Resource: "database.primary", Model: declaration.Model{Namespace: "foreign", Queries: []declaration.Query{query},
					Tables: []declaration.Table{{ID: "records", Columns: []declaration.Column{{ID: "id", Type: declaration.TypeInt64}}}},
				}},
			}
			plans, err := compiler.CompilePlans(members)
			if err != nil || len(plans) != 1 {
				t.Fatalf("imported %s rejected: %#v, %v", operation, plans, err)
			}
			compiled := plans[0].Plan.Statements[0]
			if !strings.Contains(compiled.SQL, `"foreign"."records"`) || !reflect.DeepEqual(compiled.Args, []database.Argument{database.InputArgument(database.ValueInt64, "id")}) || compiled.Affected.Set != (operation != declaration.OperationSelect) {
				t.Fatalf("imported operation contract changed: %#v", compiled)
			}
		})
	}
}

func checkResolvedImportedPlan(t *testing.T, roots []analyzer.Root) {
	t.Helper()
	members := importedPlanMembers(roots)
	before, err := json.Marshal(members)
	if err != nil {
		t.Fatal(err)
	}
	plans, err := compiler.CompilePlans(members)
	if err != nil || len(plans) != 1 {
		t.Fatalf("compile imported plan: %#v, %v", plans, err)
	}
	statements := plans[0].Plan.Statements
	if !strings.Contains(statements[0].SQL, `"accounts"."records"`) || !strings.Contains(statements[1].SQL, `"sessions"."records"`) || !strings.Contains(statements[2].SQL, `"accounts"."records"`) || statements[0].ResultColumns[0].Kind != database.ValueInt64 || statements[1].ResultColumns[0].Kind != database.ValueString {
		t.Fatal("same-symbol local and imported queries were conflated")
	}
	if !reflect.DeepEqual(statements[2].Args[1], database.ResultArgument(database.ValueString, "session", 0)) {
		t.Fatalf("imported result did not bind later local query: %#v", statements[2].Args)
	}
	if !reflect.DeepEqual(statements[1].Args[0], database.ResultArgument(database.ValueInt64, "account", 0)) || !strings.Contains(statements[3].SQL, `"accounts"."operations"`) {
		t.Fatalf("account result or operation receipt lost: %#v", statements)
	}
	members[0], members[1] = members[1], members[0]
	if repeated, err := compiler.CompilePlans(members); err != nil || !reflect.DeepEqual(plans, repeated) {
		t.Fatal("input order changed compiled plan", err)
	}
	members[0], members[1] = members[1], members[0]
	after, err := json.Marshal(members)
	if err != nil || string(before) != string(after) {
		t.Fatal("plan compilation mutated source models", err)
	}
	for _, test := range []struct {
		name string
		edit func([]compiler.SchemaMember) []compiler.SchemaMember
	}{
		{"inactive member", func(ms []compiler.SchemaMember) []compiler.SchemaMember { return ms[:1] }},
		{"missing query", func(ms []compiler.SchemaMember) []compiler.SchemaMember { ms[1].Model.Queries = nil; return ms }},
		{"missing foreign binding", func(ms []compiler.SchemaMember) []compiler.SchemaMember {
			ms[0].Model.Plans[0].Statements[1].Bindings = nil
			return ms
		}},
		{"foreign assertion", func(ms []compiler.SchemaMember) []compiler.SchemaMember {
			ms[0].Model.Plans[0].Statements[1].Affected = declaration.AffectedRows{}
			return ms
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var changed []compiler.SchemaMember
			if err := json.Unmarshal(before, &changed); err != nil {
				t.Fatal(err)
			}
			changed = test.edit(changed)
			if got, err := compiler.CompilePlans(changed); !errors.Is(err, compiler.ErrPlanCompilation) || len(got) != 0 {
				t.Fatalf("invalid imported contract returned plans: %#v, %v", got, err)
			}
			if got, err := compiler.CompileAccessProviders(changed, roots); !errors.Is(err, compiler.ErrAccessCompilation) || len(got) != 0 {
				t.Fatalf("invalid imported contract returned providers: %#v, %v", got, err)
			}
		})
	}
	for i := range members {
		if members[i].MemberID == "sessions.member/v1" {
			members[i].Resource = "database.other"
		}
	}
	if got, err := compiler.CompilePlans(members); !errors.Is(err, compiler.ErrCrossResourceReference) || len(got) != 0 {
		t.Fatalf("cross-Resource compiled plan returned artifacts: %#v, %v", got, err)
	}
}

func analyzeImportedPlan(t *testing.T, file, from, to string) (string, protocol.AnalyzeRequest, protocol.AnalyzeResponse) {
	t.Helper()
	directory := t.TempDir()
	repository, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	writeAggregateFile(t, directory, "go.mod", []byte(fmt.Sprintf("module example.com/importedplan\n\ngo 1.26\n\nrequire github.com/plystra/data v0.0.0\n\nreplace github.com/plystra/data => %q\n", filepath.ToSlash(repository))))
	writeAggregateFile(t, directory, "plystra.yaml", []byte("project: importedplan\n"))
	for _, entry := range []struct{ source, target string }{{"contract.go.txt", "contract/contract.go"}, {"members.go.txt", "model/members.go"}, {"sessions.go.txt", "sessions/resource.go"}} {
		source, err := os.ReadFile(filepath.Join("testdata", "imported-plan", entry.source))
		if err != nil {
			t.Fatal(err)
		}
		if file == entry.source {
			if !strings.Contains(string(source), from) {
				t.Fatal("rejection fixture did not change source")
			}
			source = []byte(strings.ReplaceAll(string(source), from, to))
		}
		writeAggregateFile(t, directory, entry.target, source)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	staged, err := project.StageAnalyzeInput(ctx, directory, filepath.Join(t.TempDir(), "snapshot"), project.SourceOptions{Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	request := protocol.AnalyzeRequest{Schema: protocol.AnalyzeSchema, Phase: protocol.AnalyzePhase, RequestID: "imported-plan",
		Compiler: protocol.CompilerIdentity{ModulePath: protocol.ModulePath, ModuleVersion: "v0.0.0-test", ModuleChecksum: "h1:" + base64.StdEncoding.EncodeToString(make([]byte, 32)), ManifestDigest: "sha256:" + strings.Repeat("2", 64), CommandImportPath: protocol.CommandImportPath, AnalyzeProtocol: protocol.AnalyzeSchema, EmitProtocol: protocol.EmitSchema, DeclarationLanguage: protocol.DeclarationLanguage, GoToolchain: runtime.Version()},
		Build:    staged.Build, Limits: staged.Manifest.Limits, Snapshot: staged.Manifest,
	}
	request.InputDigest, err = protocol.AnalyzeInputDigest(request.Snapshot, request.Build)
	if err != nil {
		t.Fatal(err)
	}
	var response protocol.AnalyzeResponse
	aggregateFrame(t, request, &response)
	if err := protocol.ValidateAnalyzeResponse(request, response); err != nil {
		t.Fatal(err)
	}
	if file == "" && (response.Status != protocol.StatusSucceeded || len(response.Output.Roots) != 2) {
		t.Fatalf("imported plan source rejected: %#v", response.Diagnostics)
	}
	return directory, request, response
}

func importedPlanAssignments() ([]project.Assignment, project.ConfiguredResources) {
	return []project.Assignment{{MemberID: "accounts.member/v1", Resource: "database.primary", Access: "access.accounts"}, {MemberID: "sessions.member/v1", Resource: "database.primary", Access: "access.sessions"}},
		project.ConfiguredResources{ModulePath: "example.com/importedplan", Instances: []project.ConfiguredResource{
			{Name: "access.accounts", Provider: "example.com/importedplan/dataaccess.New", SourcePath: "plystra.yaml", SourceLine: 3, SourceColumn: 7},
			{Name: "access.sessions", Provider: "example.com/importedplan/dataaccess.Sessions", SourcePath: "plystra.yaml", SourceLine: 4, SourceColumn: 7},
			{Name: "database.primary", Provider: "github.com/plystra/data/postgres.New", SourcePath: "plystra.yaml", SourceLine: 5, SourceColumn: 7, ProviderVisible: true, ResourceID: "data.database/v1"},
		}}
}

func importedPlanEmitRequest(t *testing.T, analysis protocol.AnalyzeRequest, response protocol.AnalyzeResponse) protocol.EmitRequest {
	t.Helper()
	assignments, configured := importedPlanAssignments()
	request, err := project.PrepareEmitRequest("example.com/importedplan", analysis, response, assignments, configured)
	if err != nil {
		t.Fatal(err)
	}
	return request
}

func importedPlanMembers(roots []analyzer.Root) []compiler.SchemaMember {
	members := make([]compiler.SchemaMember, 0, len(roots))
	for _, root := range roots {
		members = append(members, compiler.SchemaMember{MemberID: root.MemberID, Resource: "database.primary", Model: root.Model})
	}
	return members
}

func writeImportedPlanArtifacts(t *testing.T, directory string, response protocol.EmitResponse) {
	t.Helper()
	providers := 0
	for _, artifact := range response.Output.Artifacts {
		if strings.HasSuffix(artifact.Path, "/provider.go") {
			providers++
		}
		writeAggregateFile(t, directory, artifact.Path, artifact.Bytes)
	}
	if providers != 2 {
		t.Fatalf("expected two independently generated access providers, got %d", providers)
	}
}
