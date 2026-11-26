package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/contracts"
	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/sarif"
	"github.com/chasedputnam/pyra/internal/testkit"
	"github.com/chasedputnam/pyra/internal/workspace"
)

const fixtureOpenAPIBase = `openapi: 3.0.3
paths:
  /users/{id}:
    get:
      responses:
        "200":
          content:
            application/json:
              schema:
                type: object
                properties:
                  id: {type: string}
                  email: {type: string}
  /orders:
    post:
      responses: {}
  /legacy:
    get:
      responses: {}
`

const fixtureOpenAPIHead = `openapi: 3.0.3
paths:
  /users/{id}:
    get:
      responses:
        "200":
          content:
            application/json:
              schema:
                type: object
                properties:
                  id: {type: string}
  /orders:
    post:
      responses: {}
`

// contractWorkspace builds the two-member fixture of OKF-9S2QKMXCJ897 (a Go
// chi provider with an OpenAPI document and a TypeScript axios consumer) plus
// a shared package member, with the api member under git so its OpenAPI
// history can be compared.
func contractWorkspace(t *testing.T, rules workspace.WorkspaceRules) string {
	t.Helper()
	root := t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	testkit.WriteTree(t, root, map[string]string{
		"api/go.mod": "module example.com/api\n\ngo 1.22\n",
		"api/main.go": `package main

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

func main() {
	r := chi.NewRouter()
	r.Get("/users/{id}", getUser)
	r.Post("/orders", createOrder)
	http.ListenAndServe(":8080", r)
}

func register(r chi.Router) {
	r.Get("/admin/stats", stats)
}
`,
		"api/openapi.yaml": fixtureOpenAPIBase,
		"web/package.json": `{"name": "@acme/web", "dependencies": {"@acme/shared": "1.0.0", "axios": "1"}}`,
		"web/src/client.ts": `import axios from 'axios';

const api = axios.create({ baseURL: 'http://api.internal' });

export async function run(id: string, url: string) {
  await api.get(` + "`/users/${id}`" + `);
  await axios.post('http://api.internal/orders');
  await api.get('/svc/admin/stats');
  await api.get('/legacy');
  await fetch(url);
  await fetch(` + "`/files/x-${id}`" + `);
}
`,
		"shared/package.json": `{"name": "@acme/shared"}`,
		"shared/index.js":     "export const x = 1;\n",
		"canon/keep.md":       "# Canon root\n",
	})
	gitCmd(t, filepath.Join(root, "api"), "init")
	gitCmd(t, filepath.Join(root, "api"), "add", ".")
	gitCmd(t, filepath.Join(root, "api"), "commit", "-m", "base")
	if err := os.WriteFile(filepath.Join(root, "api", "openapi.yaml"), []byte(fixtureOpenAPIHead), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := workspace.NewManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"api", "web", "shared"} {
		if err := m.AddRepository(name, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	m.Rules = rules
	if err := os.MkdirAll(filepath.Dir(workspace.ManifestPath(root)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := m.Save(workspace.ManifestPath(root)); err != nil {
		t.Fatal(err)
	}
	return root
}

func loadManifest(t *testing.T, root string) workspace.Manifest {
	t.Helper()
	m, err := workspace.Load(workspace.ManifestPath(root))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestWorkspaceContracts_EndToEnd(t *testing.T) {
	testkit.WithNoNetwork(t)
	root := contractWorkspace(t, workspace.WorkspaceRules{Forbidden: []string{"web->shared"}})
	m := loadManifest(t, root)
	built, _, err := workspace.EnsureEdges(context.Background(), m, true)
	if err != nil {
		t.Fatal(err)
	}

	// Links: exact for static calls, candidate for the prefix-unknown route.
	var links []string
	for _, l := range built.Contracts.Links {
		links = append(links, l.Match+" "+l.Provider.Repo+":"+l.Provider.File+" "+l.Provider.ID+" <- "+l.Consumer.Repo+":"+l.Consumer.File)
	}
	for _, want := range []string{
		"exact api:main.go http::GET::/users/{} <- web:src/client.ts",
		"exact api:openapi.yaml http::GET::/users/{} <- web:src/client.ts",
		"exact api:main.go http::POST::/orders <- web:src/client.ts",
		"candidate api:main.go http::GET::/admin/stats <- web:src/client.ts",
	} {
		if !containsString(links, want) {
			t.Errorf("missing link %q in\n  %s", want, strings.Join(links, "\n  "))
		}
	}
	// Every link cites both ends (REQ-303).
	for _, l := range built.Contracts.Links {
		if l.Provider.File == "" || l.Provider.Line == 0 || l.Consumer.File == "" || l.Consumer.Line == 0 {
			t.Errorf("link without evidence: %+v", l)
		}
	}
	// Unmatched consumers keep their reasons (REQ-204).
	reasons := map[string]bool{}
	for _, c := range built.Contracts.Contracts {
		if c.Unmatched != "" {
			reasons[c.Unmatched] = true
		}
	}
	if !reasons[contracts.UnmatchedUnknownBase] || !reasons[contracts.UnmatchedDynamicURL] {
		t.Errorf("unmatched reasons = %v", reasons)
	}
	// Edges: web → api over HTTP, web → shared through package.json.
	kinds := map[string]string{}
	for _, e := range built.Edges.Edges {
		kinds[e.FromRepository+"->"+e.ToRepository+":"+e.Kind] = e.Match
	}
	if kinds["web->api:http"] != contracts.MatchExact || kinds["web->shared:package"] != contracts.MatchExact {
		t.Fatalf("edges = %v", kinds)
	}

	// Persisted under the workspace's .pyra/intelligence, never a Canon root.
	for _, f := range []string{"contracts.json", "edges.json"} {
		if _, err := os.Stat(filepath.Join(root, ".pyra", "intelligence", "workspace", f)); err != nil {
			t.Errorf("missing %s: %v", f, err)
		}
	}
	for _, canonRoot := range config.Default().CanonRoots {
		_ = filepath.Walk(filepath.Join(root, canonRoot), func(p string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() && filepath.Base(p) != "keep.md" {
				t.Errorf("workspace code wrote under Canon root: %s", p)
			}
			return nil
		})
	}

	// status reports the violation from the real edges (REQ-401).
	status := captureStdout(t, func() {
		cmd := workspaceCmdFor(t, "status")
		_ = cmd.Flags().Set("root", root)
		_ = cmd.Flags().Set("json", "true")
		if err := cmd.RunE(cmd, nil); err != nil {
			t.Fatal(err)
		}
		_ = cmd.Flags().Set("json", "false")
		_ = cmd.Flags().Set("root", ".")
	})
	if !strings.Contains(status, `"violations"`) || !strings.Contains(status, `"to_repository": "shared"`) {
		t.Errorf("status lacks the web->shared violation:\n%s", status)
	}

	// check exits 1 on the forbidden edge, with SARIF at the manifest line.
	rep, mm, code, err := workspaceCheck(context.Background(), root, false, false)
	if err != nil || code != 1 || len(rep.Violations) != 1 {
		t.Fatalf("check = %+v code %d err %v", rep, code, err)
	}
	doc := sarif.FromIssues("pyra-workspace-check", "test", checkIssues(mm, rep))
	b, _ := json.Marshal(doc)
	if !strings.Contains(string(b), ruleForbiddenEdge) || !strings.Contains(string(b), "web/package.json") {
		t.Errorf("SARIF lacks the forbidden edge location: %s", b)
	}

	// Cross-repository blast radius names each consumer's repository (REQ-501, REQ-503).
	spec, _ := intelligence.ToolSpecByName("get_blast_radius")
	env, handled, err := workspace.CallTool(context.Background(), root, spec, map[string]any{"repo": "all", "target": "api:main.go"}, func(r string) (intelligence.Repository, error) { return newIntelRepository(r) })
	if err != nil || !handled {
		t.Fatalf("blast radius: handled=%v err=%v", handled, err)
	}
	var blast workspace.CrossBlast
	if err := json.Unmarshal(env.Result.Data, &blast); err != nil {
		t.Fatal(err)
	}
	if blast.Repository != "api" || len(blast.Consumers) == 0 {
		t.Fatalf("blast = %+v", blast)
	}
	for _, c := range blast.Consumers {
		if c.Repository != "web" || c.File != "src/client.ts" || c.Match == "" {
			t.Errorf("consumer %+v", c)
		}
	}
	for _, it := range env.Result.Items {
		if it.Repository == "" {
			t.Errorf("item without repository: %+v", it)
		}
	}
	if env.Meta.EvidenceBasis != intelligence.BasisWorkspace {
		t.Errorf("evidence basis = %s", env.Meta.EvidenceBasis)
	}

	// Conformance and architecture in workspace mode use the edges (REQ-405).
	conf, _ := intelligence.ToolSpecByName("get_conformance")
	cenv, _, err := workspace.CallTool(context.Background(), root, conf, map[string]any{"repo": "all"}, nil)
	if err != nil || len(cenv.Result.Items) != 1 || cenv.Result.Items[0].Repository != "web" {
		t.Fatalf("conformance = %+v err %v", cenv.Result.Items, err)
	}

	// breaking reports the removed operation and its linked consumer.
	br, err := workspaceBreaking(context.Background(), root, "api", "HEAD", "", "")
	if err != nil {
		t.Fatal(err)
	}
	var kindsFound []string
	var legacyConsumers int
	for _, s := range br.Specs {
		for _, f := range s.Comparison.Findings {
			kindsFound = append(kindsFound, f.Kind+" "+f.Operation+" "+f.Property)
			if f.Kind == contracts.BreakRemovedOperation {
				legacyConsumers = len(f.Consumers)
			}
		}
	}
	sort.Strings(kindsFound)
	want := []string{"removed_operation http::GET::/legacy ", "removed_response_property http::GET::/users/{} email"}
	if strings.Join(kindsFound, "|") != strings.Join(want, "|") || legacyConsumers != 1 {
		t.Fatalf("breaking findings = %q (legacy consumers %d)", kindsFound, legacyConsumers)
	}
	// An absent base document is uncertain, never a removal (REQ-606).
	gitCmd(t, filepath.Join(root, "api"), "rm", "-q", "--cached", "openapi.yaml")
	gitCmd(t, filepath.Join(root, "api"), "commit", "-q", "-m", "drop spec")
	un, err := workspaceBreaking(context.Background(), root, "api", "HEAD", "", "openapi.yaml")
	if err != nil || len(un.Specs) != 1 || un.Specs[0].Comparison.Status != contracts.ComparisonUncertain || len(un.Specs[0].Comparison.Findings) != 0 {
		t.Fatalf("absent base = %+v err %v", un, err)
	}
}

func TestWorkspaceCheck_ConformantExitsZero(t *testing.T) {
	root := contractWorkspace(t, workspace.WorkspaceRules{})
	rep, _, code, err := workspaceCheck(context.Background(), root, true, false)
	if err != nil || code != 0 || rep.Status != "pass" {
		t.Fatalf("check = %+v code %d err %v", rep, code, err)
	}
}

// A member that disappears yields a failure entry, and the rest still link
// (REQ-504).
func TestWorkspaceContracts_MemberUnavailable(t *testing.T) {
	root := contractWorkspace(t, workspace.WorkspaceRules{})
	if err := os.RemoveAll(filepath.Join(root, "shared")); err != nil {
		t.Fatal(err)
	}
	m := loadManifest(t, root)
	built, _, err := workspace.EnsureEdges(context.Background(), m, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(built.Edges.Failures) != 1 || built.Edges.Failures[0].Repository != "shared" {
		t.Fatalf("failures = %+v", built.Edges.Failures)
	}
	if len(built.Contracts.Links) == 0 {
		t.Fatal("available members stopped linking")
	}
	rep, _, code, _ := workspaceCheck(context.Background(), root, false, true)
	if code != 1 || len(rep.Failures) != 1 {
		t.Fatalf("--strict check = %+v code %d", rep, code)
	}
	list, _ := intelligence.ToolSpecByName("list_repos")
	env, _, err := workspace.CallTool(context.Background(), root, list, map[string]any{"repo": "all"}, nil)
	if err != nil || len(env.Result.Items) != 3 {
		t.Fatalf("list_repos = %+v err %v", env.Result.Items, err)
	}
}

// REQ-804: extraction and linking are byte-identical across runs.
func TestWorkspaceContracts_Deterministic(t *testing.T) {
	root := contractWorkspace(t, workspace.WorkspaceRules{})
	m := loadManifest(t, root)
	testkit.AssertDeterministic(t, func() []byte {
		if _, _, err := workspace.EnsureEdges(context.Background(), m, true); err != nil {
			t.Fatal(err)
		}
		var all []byte
		for _, f := range []string{"contracts.json", "edges.json"} {
			b, err := os.ReadFile(filepath.Join(workspace.DataDir(root), f))
			if err != nil {
				t.Fatal(err)
			}
			all = append(all, b...)
		}
		return all
	})
}

func workspaceCmdFor(t *testing.T, name string) *cobra.Command {
	t.Helper()
	for _, c := range rootCmd.Commands() {
		if c.Name() == "workspace" {
			for _, sub := range c.Commands() {
				if sub.Name() == name {
					return sub
				}
			}
		}
	}
	t.Fatalf("no workspace %s command", name)
	return nil
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func runWorkspaceSub(t *testing.T, name, root string, jsonOut bool) string {
	t.Helper()
	cmd := workspaceCmdFor(t, name)
	_ = cmd.Flags().Set("root", root)
	if jsonOut {
		_ = cmd.Flags().Set("json", "true")
	}
	defer func() {
		_ = cmd.Flags().Set("root", ".")
		_ = cmd.Flags().Set("json", "false")
	}()
	return captureStdout(t, func() {
		if err := cmd.RunE(cmd, nil); err != nil {
			t.Fatal(err)
		}
	})
}

// Contract fixture parity-cli-workspace-check (OKF-9S2QKMXCJ897 REQ-402–REQ-404).
func TestWorkspaceContract_Check(t *testing.T) {
	bad := contractWorkspace(t, workspace.WorkspaceRules{Forbidden: []string{"web->shared"}})
	rep, m, code, err := workspaceCheck(context.Background(), bad, true, false)
	if err != nil || code != 1 || rep.Status != "fail" || len(rep.Violations) != 1 {
		t.Fatalf("forbidden edge: %+v code %d err %v", rep, code, err)
	}
	b, _ := json.Marshal(sarif.FromIssues("pyra-workspace-check", "test", checkIssues(m, rep)))
	if !strings.Contains(string(b), `"ruleId":"`+ruleForbiddenEdge+`"`) || !strings.Contains(string(b), "web/package.json") {
		t.Errorf("SARIF: %s", b)
	}
	good := contractWorkspace(t, workspace.WorkspaceRules{Allowed: []string{"web->api", "web->shared"}})
	if rep, _, code, err := workspaceCheck(context.Background(), good, true, false); err != nil || code != 0 || rep.Status != "pass" {
		t.Fatalf("conformant: %+v code %d err %v", rep, code, err)
	}
}

// Contract fixture parity-mcp-get-conformance (REQ-405, REQ-607).
func TestWorkspaceContract_Conformance(t *testing.T) {
	root := contractWorkspace(t, workspace.WorkspaceRules{Forbidden: []string{"web->shared"}})
	conf, _ := intelligence.ToolSpecByName("get_conformance")
	env, handled, err := workspace.CallTool(context.Background(), root, conf, map[string]any{"repo": "all"}, nil)
	if err != nil || !handled || len(env.Result.Items) != 1 || !strings.HasPrefix(env.Result.Items[0].ID, "violation:web->shared") {
		t.Fatalf("conformance = %+v handled %v err %v", env.Result.Items, handled, err)
	}
	arch, _ := intelligence.ToolSpecByName("get_architecture")
	aenv, _, err := workspace.CallTool(context.Background(), root, arch, map[string]any{"repo": "all"}, nil)
	if err != nil || len(aenv.Result.Items) != 2 {
		t.Fatalf("architecture = %+v err %v", aenv.Result.Items, err)
	}
	for _, it := range aenv.Result.Items {
		if it.Repository != "web" || len(it.Evidence) == 0 {
			t.Errorf("architecture item %+v", it)
		}
	}
	// repo=<member> runs the tool on that member and attributes its items.
	if r, err := newIntelRepository(filepath.Join(root, "api")); err == nil {
		if _, err := r.Refresh(context.Background(), intelligence.RefreshRequest{Full: true}); err != nil {
			t.Fatal(err)
		}
	}
	member, handled, err := workspace.CallTool(context.Background(), root, arch, map[string]any{"repo": "api"}, func(r string) (intelligence.Repository, error) { return newIntelRepository(r) })
	if err != nil || !handled {
		t.Fatalf("member call: handled %v err %v", handled, err)
	}
	for _, it := range member.Result.Items {
		if it.Repository != "api" {
			t.Errorf("member item %+v", it)
		}
	}
	if _, _, err := workspace.CallTool(context.Background(), root, arch, map[string]any{"repo": "nope"}, nil); err == nil {
		t.Error("an unknown member must be an error")
	}
}

// Contract fixture parity-cli-workspace-scan.
func TestWorkspaceContract_Scan(t *testing.T) {
	root := contractWorkspace(t, workspace.WorkspaceRules{})
	var s workspaceScanSummary
	if err := json.Unmarshal([]byte(runWorkspaceSub(t, "scan", root, true)), &s); err != nil {
		t.Fatal(err)
	}
	if s.Providers == 0 || s.Exact == 0 || s.Candidate == 0 || s.Edges != 2 || s.Unmatched[contracts.UnmatchedDynamicURL] != 1 {
		t.Fatalf("scan summary = %+v", s)
	}
}

// Contract fixture parity-cli-workspace-diagnostics.
func TestWorkspaceContract_Diagnostics(t *testing.T) {
	root := contractWorkspace(t, workspace.WorkspaceRules{})
	if err := os.RemoveAll(filepath.Join(root, "shared")); err != nil {
		t.Fatal(err)
	}
	var d struct {
		Failures  []workspace.Failure  `json:"failures"`
		Unmatched []contracts.Contract `json:"unmatched"`
	}
	if err := json.Unmarshal([]byte(runWorkspaceSub(t, "diagnostics", root, true)), &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Failures) != 1 || d.Failures[0].Repository != "shared" || len(d.Unmatched) != 2 {
		t.Fatalf("diagnostics = %+v", d)
	}
}

// TestWorkspaceCallToolHonorsOffset proves budget retry arguments page
// cross-repository results (OKF-6XT62SP2VB99 REQ-403): offset/limit windows
// return the entries after the first page, in order, with no overlap.
func TestWorkspaceCallToolHonorsOffset(t *testing.T) {
	root := contractWorkspace(t, workspace.WorkspaceRules{Forbidden: []string{"web->shared"}})
	arch, _ := intelligence.ToolSpecByName("get_architecture")
	call := func(args map[string]any) []string {
		env, handled, err := workspace.CallTool(context.Background(), root, arch, args, nil)
		if err != nil || !handled {
			t.Fatalf("CallTool(%v): handled=%v err=%v", args, handled, err)
		}
		var ids []string
		for _, it := range env.Result.Items {
			ids = append(ids, it.ID)
		}
		return ids
	}
	all := call(map[string]any{"repo": "all", "limit": float64(100)})
	if len(all) < 2 {
		t.Fatalf("fixture needs at least 2 architecture items, got %v", all)
	}
	first := call(map[string]any{"repo": "all", "limit": float64(1)})
	rest := call(map[string]any{"repo": "all", "offset": float64(1), "limit": float64(100)})
	if got := append(append([]string(nil), first...), rest...); strings.Join(got, ",") != strings.Join(all, ",") {
		t.Errorf("first page + offset page = %v, want %v", got, all)
	}
}

// TestWorkspaceSearchHonorsOffset proves federated search pages past the
// first window: each member is asked for offset+limit entries, so a retry
// returns the entries after the first page (OKF-6XT62SP2VB99 REQ-403).
func TestWorkspaceSearchHonorsOffset(t *testing.T) {
	root := contractWorkspace(t, workspace.WorkspaceRules{})
	for _, r := range loadManifest(t, root).Repositories {
		repo, err := newIntelRepository(r.Path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := repo.Refresh(context.Background(), intelligence.RefreshRequest{Full: true}); err != nil {
			t.Fatal(err)
		}
	}
	search, _ := intelligence.ToolSpecByName("search_codebase")
	open := func(r string) (intelligence.Repository, error) { return newIntelRepository(r) }
	ids := func(args map[string]any) []string {
		env, handled, err := workspace.CallTool(context.Background(), root, search, args, open)
		if err != nil || !handled {
			t.Fatalf("CallTool(%v): handled=%v err=%v", args, handled, err)
		}
		var out []string
		for _, it := range env.Result.Items {
			out = append(out, it.Repository+"|"+it.ID)
		}
		return out
	}
	all := ids(map[string]any{"repo": "all", "query": "e", "limit": float64(100)})
	if len(all) < 3 {
		t.Fatalf("fixture search must return at least 3 items across members, got %v", all)
	}
	// Page through one entry at a time, as chunked retries do.
	var paged []string
	for off := 0; off < len(all); off++ {
		paged = append(paged, ids(map[string]any{"repo": "all", "query": "e", "offset": float64(off), "limit": float64(1)})...)
	}
	if strings.Join(paged, ",") != strings.Join(all, ",") {
		t.Errorf("one-entry pages = %v, want %v", paged, all)
	}
}
