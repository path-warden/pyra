package cli

// Per-capability contract tests for the parity ledger's implemented CLI entries
// (OKF-27TJ9XVBF6DY REQ-503). Each test asserts the observable behavior of the
// requirement the entry traces to in OKF-1S8PK4X03JRA, not merely that the
// command produces output.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/pflag"

	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/httpapi"
	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/knowledge"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// runContract invokes a CLI route and restores every flag it set, so the
// shared Cobra commands carry no state into later tests.
func runContract(t *testing.T, root string, route, args []string, flags map[string]string) string {
	t.Helper()
	out, _ := invokeParityCommand(t, root, route, args, flags, false)
	cmd, _, err := rootCmd.Find(route)
	if err != nil {
		t.Fatal(err)
	}
	for name := range flags {
		f := cmd.Flags().Lookup(name)
		if sv, ok := f.Value.(pflag.SliceValue); ok {
			_ = sv.Replace(nil)
		} else {
			_ = f.Value.Set(f.DefValue)
		}
		f.Changed = false
	}
	return out
}

func decodeContract(t *testing.T, out string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(out), v); err != nil {
		t.Fatalf("output is not the expected JSON: %v\n%s", err, out)
	}
}

func contractRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	for name, body := range map[string]string{
		"a.go":                 "package fixture\n\nfunc Entry() { Used() }\n\nfunc Used() {}\n",
		"a_test.go":            "package fixture\n\nimport \"testing\"\n\nfunc TestEntry(t *testing.T) { Entry() }\n",
		"c.go":                 "package fixture\n\nfunc Gone() {}\n",
		"config/settings.yaml": "mode: test\n",
		"README.md":            "# Fixture\n",
		".okf/config.yaml":     config.Render(config.Default()),
		"canon/keep.md":        "canon content\n",
	} {
		writeGateFile(t, root, name, body)
	}
	return root
}

func contractSymbols(t *testing.T, root, query string) []intelligence.QueryItem {
	t.Helper()
	var res intelligence.QueryResult
	decodeContract(t, runContract(t, root, []string{"intel", "symbol"}, []string{query}, nil), &res)
	return res.Items
}

func contractStatus(t *testing.T, root string) intelligence.StatusResult {
	t.Helper()
	var st intelligence.StatusResult
	decodeContract(t, runContract(t, root, []string{"status"}, nil, nil), &st)
	return st
}

// init — REQ-301: source, test, configuration, and documentation files are
// parsed into a persistent index whose symbols later queries can read.
func TestCLIContract_InitBuildsPersistentIndex(t *testing.T) {
	root := contractRepo(t)
	var res intelligence.RefreshResult
	decodeContract(t, runContract(t, root, []string{"intel", "init"}, nil, nil), &res)
	if res.Updated < 5 {
		t.Fatalf("init indexed %d files, want the source, test, config, and doc files", res.Updated)
	}
	if _, err := os.Stat(filepath.Join(root, ".pyra", "intelligence", "manifest.json")); err != nil {
		t.Fatalf("index was not persisted: %v", err)
	}
	st := contractStatus(t, root)
	if !st.Available || st.Counts.Files < 5 || st.Counts.Symbols < 3 {
		t.Fatalf("status after init = %+v", st)
	}
	names := map[string]bool{}
	for _, it := range contractSymbols(t, root, "") {
		names[it.Title] = true
	}
	for _, want := range []string{"Entry", "Used", "TestEntry"} {
		if !names[want] {
			t.Errorf("symbol %s (source or test) not indexed: %v", want, names)
		}
	}
}

// update — REQ-304: an update of selected paths re-indexes only those paths,
// picking up new symbols, dropping removed ones, and keeping the rest.
func TestCLIContract_UpdateIsIncremental(t *testing.T) {
	root := contractRepo(t)
	runContract(t, root, []string{"intel", "init"}, nil, nil)
	writeGateFile(t, root, "a.go", "package fixture\n\nfunc Entry() { Used() }\n\nfunc Used() {}\n\nfunc Added() {}\n")
	if err := os.Remove(filepath.Join(root, "c.go")); err != nil {
		t.Fatal(err)
	}
	var res intelligence.RefreshResult
	decodeContract(t, runContract(t, root, []string{"intel", "update"}, []string{"a.go", "c.go"}, nil), &res)
	if len(contractSymbols(t, root, "Added")) == 0 {
		t.Error("update did not index the new symbol in a.go")
	}
	if len(contractSymbols(t, root, "Gone")) != 0 {
		t.Error("update kept symbols from the removed c.go")
	}
	if len(contractSymbols(t, root, "TestEntry")) == 0 {
		t.Error("update dropped symbols from an unselected file")
	}
}

// reindex — REQ-306: a full rebuild runs without any LLM or network call and
// reflects the current tree.
func TestCLIContract_ReindexRebuildsOffline(t *testing.T) {
	root := contractRepo(t)
	runContract(t, root, []string{"intel", "init"}, nil, nil)
	if err := os.Remove(filepath.Join(root, "c.go")); err != nil {
		t.Fatal(err)
	}
	testkit.WithNoNetwork(t)
	runContract(t, root, []string{"intel", "reindex"}, nil, nil)
	if len(contractSymbols(t, root, "Gone")) != 0 {
		t.Fatal("reindex kept a symbol from a deleted file")
	}
	if len(contractSymbols(t, root, "Entry")) == 0 {
		t.Fatal("reindex lost current symbols")
	}
}

// delete — REQ-307: only Pyra-owned intelligence data is removed; Canon,
// source, and configuration are preserved, and nothing is removed without --apply.
func TestCLIContract_DeleteRemovesOnlyIntelligence(t *testing.T) {
	root := contractRepo(t)
	runContract(t, root, []string{"intel", "init"}, nil, nil)
	intelDir := filepath.Join(root, ".pyra", "intelligence")
	var plan struct {
		Remove []string `json:"remove"`
	}
	decodeContract(t, runContract(t, root, []string{"intel", "delete"}, nil, nil), &plan)
	if len(plan.Remove) == 0 {
		t.Fatal("delete plan lists nothing to remove")
	}
	for _, p := range plan.Remove {
		if !strings.Contains(filepath.ToSlash(p), ".pyra/") {
			t.Fatalf("delete plan selects a non-Pyra path: %s", p)
		}
	}
	if _, err := os.Stat(intelDir); err != nil {
		t.Fatal("delete without --apply removed data")
	}
	runContract(t, root, []string{"intel", "delete"}, nil, map[string]string{"apply": "true"})
	if _, err := os.Stat(intelDir); !os.IsNotExist(err) {
		t.Fatal("delete --apply kept the intelligence snapshot")
	}
	for _, keep := range []string{"canon/keep.md", "a.go", ".okf/config.yaml", "config/settings.yaml"} {
		if _, err := os.Stat(filepath.Join(root, keep)); err != nil {
			t.Errorf("delete removed %s: %v", keep, err)
		}
	}
}

// expand — REQ-407: expanding one knowledge page regenerates only that page.
func TestCLIContract_ExpandIsScopedToOnePage(t *testing.T) {
	root := contractRepo(t)
	runContract(t, root, []string{"intel", "init"}, nil, nil)
	runContract(t, root, []string{"intel", "knowledge", "generate"}, nil, nil)
	before, err := knowledge.NewStore(root).Load()
	if err != nil {
		t.Fatal(err)
	}
	var page knowledge.Page
	decodeContract(t, runContract(t, root, []string{"intel", "knowledge", "expand"}, []string{"overview"}, nil), &page)
	if page.ID != "overview" || len(page.Facts) == 0 {
		t.Fatalf("expanded page = %+v", page)
	}
	after, err := knowledge.NewStore(root).Load()
	if err != nil {
		t.Fatal(err)
	}
	pages := func(m knowledge.Model) map[string]string {
		out := map[string]string{}
		for _, p := range m.Pages {
			b, _ := json.Marshal(p)
			out[p.ID] = string(b)
		}
		return out
	}
	b, a := pages(before), pages(after)
	for id, body := range b {
		if id != "overview" && a[id] != body {
			t.Errorf("expanding overview changed page %s", id)
		}
	}
	if _, err := invokeExpectingError(t, root, []string{"intel", "knowledge", "expand"}, []string{"no-such-page"}); err == nil {
		t.Error("expanding an unknown page must fail")
	}
}

// invokeExpectingError runs a route whose RunE is expected to fail.
func invokeExpectingError(t *testing.T, root string, route, args []string) (string, error) {
	t.Helper()
	cmd, _, err := rootCmd.Find(route)
	if err != nil {
		t.Fatal(err)
	}
	_ = cmd.Flags().Set("root", root)
	_ = cmd.Flags().Set("json", "true")
	cmd.SetContext(context.Background())
	orig := os.Stdout
	devnull, _ := os.Open(os.DevNull)
	os.Stdout = devnull
	defer func() { os.Stdout = orig; _ = devnull.Close() }()
	return "", cmd.RunE(cmd, args)
}

// corrections — REQ-406: a correction survives regeneration, and its record
// (page, fact, evidence fingerprint) is retained.
func TestCLIContract_CorrectionsSurviveRegeneration(t *testing.T) {
	root := contractRepo(t)
	runContract(t, root, []string{"intel", "init"}, nil, nil)
	runContract(t, root, []string{"intel", "knowledge", "generate"}, nil, nil)
	model, err := knowledge.NewStore(root).Load()
	if err != nil {
		t.Fatal(err)
	}
	var target *knowledge.Page
	for i := range model.Pages {
		if len(model.Pages[i].Facts) > 0 {
			target = &model.Pages[i]
			break
		}
	}
	if target == nil {
		t.Fatal("generated knowledge has no facts to correct")
	}
	fact := target.Facts[0]
	correction := knowledge.Correction{PageID: target.ID, FactID: fact.ID, EvidenceFingerprint: knowledge.EvidenceFingerprint(fact), Text: "Corrected by a maintainer."}
	data, _ := json.Marshal(correction)
	file := filepath.Join(t.TempDir(), "correction.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	runContract(t, root, []string{"intel", "knowledge", "corrections"}, []string{file}, nil)
	runContract(t, root, []string{"intel", "knowledge", "generate"}, nil, nil)

	regenerated, err := knowledge.NewStore(root).Load()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range regenerated.Pages {
		for _, f := range p.Facts {
			if p.ID == target.ID && f.ID == fact.ID {
				found = true
				if f.Text != correction.Text {
					t.Fatalf("regeneration discarded the correction: %q", f.Text)
				}
			}
		}
	}
	if !found {
		t.Fatal("corrected fact missing after regeneration")
	}
	var records []knowledge.Correction
	decodeContract(t, runContract(t, root, []string{"intel", "knowledge", "corrections"}, nil, nil), &records)
	if len(records) != 1 || records[0] != correction {
		t.Fatalf("correction provenance not retained: %+v", records)
	}
}

// restyle and wiki-styles — REQ-409: styles are selectable and rendering in a
// style never changes the stored facts.
func TestCLIContract_StylesDoNotChangeFacts(t *testing.T) {
	root := contractRepo(t)
	runContract(t, root, []string{"intel", "init"}, nil, nil)
	runContract(t, root, []string{"intel", "knowledge", "generate"}, nil, nil)
	var styles []string
	decodeContract(t, runContract(t, root, []string{"intel", "knowledge", "styles"}, nil, nil), &styles)
	if len(styles) < 2 {
		t.Fatalf("styles = %v, want at least two selectable styles", styles)
	}
	modelPath := filepath.Join(root, ".pyra", "intelligence", "knowledge", "model.json")
	before, err := os.ReadFile(modelPath)
	if err != nil {
		t.Fatal(err)
	}
	renders := map[string]string{}
	for _, style := range styles {
		var rendered string
		decodeContract(t, runContract(t, root, []string{"intel", "knowledge", "style"}, []string{"overview"}, map[string]string{"style": style}), &rendered)
		if strings.TrimSpace(rendered) == "" {
			t.Fatalf("style %s rendered nothing", style)
		}
		renders[style] = rendered
	}
	if renders[styles[0]] == renders[styles[1]] {
		t.Error("different styles rendered identically")
	}
	after, err := os.ReadFile(modelPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("rendering a style changed the stored knowledge facts")
	}
}

// agents — REQ-1201: every target (Claude Code, Codex, VS Code, Cursor,
// OpenCode, Hermes, Pi, Kiro) is supported and plans its own configuration.
func TestCLIContract_AgentsConfigureEveryTarget(t *testing.T) {
	root := t.TempDir()
	var defs []struct{ ID, Name string }
	decodeContract(t, runContract(t, root, []string{"agents", "list"}, nil, nil), &defs)
	ids := map[string]bool{}
	for _, d := range defs {
		ids[d.ID] = true
	}
	for _, want := range []string{"claude", "codex", "vscode", "cursor", "opencode", "hermes", "pi", "kiro"} {
		if !ids[want] {
			t.Fatalf("agent %s is not supported: %v", want, defs)
		}
		var plan struct {
			Changes []struct{ Path string }
		}
		decodeContract(t, runContract(t, root, []string{"agents", "install"}, nil, map[string]string{"agent": want}), &plan)
		own := false
		for _, c := range plan.Changes {
			if filepath.Base(c.Path) != "AGENTS.md" {
				own = true
			}
		}
		if !own {
			t.Errorf("agent %s plans no configuration of its own: %+v", want, plan.Changes)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatal("agents install without --apply wrote files")
	}
}

// serve — REQ-1107: the versioned API serves repositories, search, context,
// symbols, graph, risk, health, dead code, coverage, decisions, and status, and
// refuses unauthenticated requests.
func TestCLIContract_ServeVersionedAPI(t *testing.T) {
	root := contractRepo(t)
	runContract(t, root, []string{"intel", "init"}, nil, nil)
	repo, err := newIntelRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	h, err := httpapi.NewHandler(httpapi.Config{Repository: repo, Root: root, AuthToken: "token", Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()
	call := func(path, body string, auth bool) int {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if auth {
			req.Header.Set("Authorization", "Bearer token")
		}
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if code := call("/v1/status", "{}", false); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated request status = %d", code)
	}
	for _, mode := range []string{"list_repos", "search", "context", "symbol", "get_blast_radius", "get_risk", "health", "dead_code", "why"} {
		if code := call("/v1/query", fmt.Sprintf(`{"mode":%q,"text":"Entry"}`, mode), true); code != http.StatusOK {
			t.Errorf("/v1/query mode %s status = %d", mode, code)
		}
	}
	for _, path := range []string{"/v1/status", "/v1/coverage"} {
		if code := call(path, "{}", true); code != http.StatusOK {
			t.Errorf("%s status = %d", path, code)
		}
	}
}

// mcp — REQ-1101: stdio is the default transport and serves the intelligence
// tools; the streamable HTTP transport must be enabled explicitly and requires
// authentication.
func TestCLIContract_MCPTransports(t *testing.T) {
	root := contractRepo(t)
	server, err := newStdioServer(root, "", 0, "all")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	for _, spec := range intelligence.ToolSpecs() {
		if !server.HasTool(spec.Name) {
			t.Errorf("stdio MCP server lacks %s", spec.Name)
		}
	}
	if useHTTP, _ := serveCmd.Flags().GetBool("http"); useHTTP {
		t.Fatal("HTTP transport must not be the default")
	}
	_ = serveCmd.Flags().Set("http", "true")
	err = runServe(serveCmd, []string{root})
	_ = serveCmd.Flags().Set("http", "false")
	if err == nil || !strings.Contains(err.Error(), "auth-token-env") {
		t.Fatalf("HTTP transport without authentication must be refused, got %v", err)
	}
	repo, _ := newIntelRepository(root)
	h, err := httpapi.NewHandler(httpapi.Config{Repository: repo, Root: root, AuthToken: "token", Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp/stream", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Authorization", "Bearer token")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var listed struct {
		Result struct {
			Tools []struct{ Name string } `json:"tools"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&listed); err != nil || len(listed.Result.Tools) == 0 {
		t.Fatalf("streamable HTTP tools/list: %v %+v", err, listed)
	}
}

// telemetry — REQ-1304/REQ-1305: consent defaults to disabled, is explicit and
// inspectable, persists in a private file, and status makes no network call.
func TestCLIContract_TelemetryConsent(t *testing.T) {
	root := t.TempDir()
	testkit.WithNoNetwork(t)
	status := func() bool {
		var v struct {
			Enabled bool `json:"enabled"`
		}
		decodeContract(t, runContract(t, root, []string{"telemetry", "status"}, nil, nil), &v)
		return v.Enabled
	}
	if status() {
		t.Fatal("telemetry must default to disabled")
	}
	runContract(t, root, []string{"telemetry", "enable"}, nil, nil)
	if !status() {
		t.Fatal("enabled consent did not persist")
	}
	info, err := os.Stat(filepath.Join(root, ".pyra", "intelligence", "config"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("consent file must be private: %v %v", info, err)
	}
	runContract(t, root, []string{"telemetry", "disable"}, nil, nil)
	if status() {
		t.Fatal("disabled consent did not persist")
	}
}

// login, logout, whoami — REQ-1306: login issues an expiring token stored in a
// private file outside the repository; whoami reports identity and expiry;
// logout revokes it.
func TestCLIContract_AuthLifecycle(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	var login struct {
		Authenticated bool      `json:"authenticated"`
		Token         string    `json:"token"`
		ExpiresAt     time.Time `json:"expires_at"`
	}
	decodeContract(t, runContract(t, root, []string{"auth", "login"}, nil, nil), &login)
	if !login.Authenticated || login.Token == "" || !login.ExpiresAt.After(time.Now()) {
		t.Fatalf("login = %+v", login)
	}
	path, err := credentialPath(root)
	if err != nil {
		t.Fatal(err)
	}
	if rel, _ := filepath.Rel(root, path); !strings.HasPrefix(rel, "..") {
		t.Fatalf("credentials stored inside the repository: %s", path)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("credential file must be private: %v %v", info, err)
	}
	if raw, _ := os.ReadFile(path); strings.Contains(string(raw), login.Token) {
		t.Error("the raw token is stored in plain text")
	}
	var who struct {
		Authenticated bool       `json:"authenticated"`
		ExpiresAt     *time.Time `json:"expires_at"`
	}
	decodeContract(t, runContract(t, root, []string{"auth", "whoami"}, nil, nil), &who)
	if !who.Authenticated || who.ExpiresAt == nil || !who.ExpiresAt.Equal(login.ExpiresAt) {
		t.Fatalf("whoami after login = %+v", who)
	}
	runContract(t, root, []string{"auth", "logout"}, nil, nil)
	who = struct {
		Authenticated bool       `json:"authenticated"`
		ExpiresAt     *time.Time `json:"expires_at"`
	}{}
	decodeContract(t, runContract(t, root, []string{"auth", "whoami"}, nil, nil), &who)
	if who.Authenticated {
		t.Fatal("whoami still authenticated after logout")
	}
}

// dead-code — REQ-706: unreachable symbols are reported with a confidence tier
// and a cleanup impact.
func TestCLIContract_DeadCodeTiersAndImpact(t *testing.T) {
	root := deadCodeRepo(t)
	var rep struct {
		Candidates []struct {
			Name   string `json:"name"`
			Tier   string `json:"tier"`
			Impact int    `json:"impact"`
		} `json:"candidates"`
		TotalImpact int `json:"total_impact"`
	}
	decodeContract(t, runContract(t, root, []string{"dead-code"}, []string{root}, nil), &rep)
	found := false
	for _, c := range rep.Candidates {
		if c.Name == "orphan" {
			found = true
			if c.Tier != "high" && c.Tier != "medium" && c.Tier != "low" {
				t.Errorf("orphan tier = %q", c.Tier)
			}
			if c.Impact <= 0 {
				t.Errorf("orphan cleanup impact = %d", c.Impact)
			}
		}
	}
	if !found || rep.TotalImpact <= 0 {
		t.Fatalf("dead-code report = %+v", rep)
	}
}

// risk — REQ-704: a change is ranked against the repository's own history with
// a percentile, a classification, attributable drivers, and review directives.
func TestCLIContract_RiskRanksAgainstRepositoryHistory(t *testing.T) {
	root := t.TempDir()
	gitCmd(t, root, "init")
	for i := 0; i < 24; i++ {
		writeGateFile(t, root, fmt.Sprintf("pkg/f%02d.go", i%6), fmt.Sprintf("package pkg\n\nfunc F%d() int { return %d }\n", i%6, i))
		gitCmd(t, root, "add", ".")
		gitCmd(t, root, "commit", "-m", fmt.Sprintf("change %d", i))
	}
	writeGateFile(t, root, "pkg/new.go", "package pkg\n\nfunc New() int { return F0() }\n")
	gitCmd(t, root, "add", ".")
	var rep struct {
		RankKnown  bool    `json:"rank_known"`
		Priority   string  `json:"priority"`
		Percentile float64 `json:"percentile"`
		Drivers    []any   `json:"drivers"`
		Directives []struct {
			Code string `json:"code"`
			File string `json:"file"`
		} `json:"directives"`
	}
	decodeContract(t, runContract(t, root, []string{"risk"}, nil, map[string]string{"store": root}), &rep)
	if !rep.RankKnown {
		t.Fatal("24 prior commits must be enough to rank the change")
	}
	switch rep.Priority {
	case "Below typical", "Typical", "Elevated":
	default:
		t.Fatalf("priority = %q", rep.Priority)
	}
	if rep.Percentile < 0 || rep.Percentile > 100 || len(rep.Drivers) == 0 {
		t.Fatalf("ranking evidence = %+v", rep)
	}
	missing := false
	for _, d := range rep.Directives {
		if d.Code == "risk-missing-tests" && d.File == "pkg/new.go" {
			missing = true
		}
	}
	if !missing {
		t.Fatalf("directives lack risk-missing-tests for pkg/new.go: %+v", rep.Directives)
	}
}
