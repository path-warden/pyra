package mcp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelengine"
	"github.com/chasedputnam/pyra/internal/intelligence"
	mcpapi "github.com/mark3labs/mcp-go/mcp"
)

func metaGit(t *testing.T, root string, args ...string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// metaServer builds a committed, indexed git repository served over MCP.
func metaServer(t *testing.T) (*Server, string) {
	t.Helper()
	root := t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package p\n\nfunc Entry() { Used() }\n\nfunc Used() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(".pyra/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	metaGit(t, root, "init")
	metaGit(t, root, "add", ".")
	metaGit(t, root, "commit", "-m", "seed")
	repo, err := intelligence.NewRepository(root)
	if err != nil {
		t.Fatal(err)
	}
	repo.WithAnalyzer(intelengine.New(root))
	if _, err := repo.Refresh(context.Background(), intelligence.RefreshRequest{Full: true}); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(ServerOptions{BundleDir: root, Repository: repo, MaxResultChars: 1 << 20, ToolProfile: "all"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, root
}

func callEnvelope(t *testing.T, s *Server, name string, args map[string]any) intelligence.ToolEnvelope {
	t.Helper()
	req := mcpapi.CallToolRequest{}
	req.Params.Name = name
	req.Params.Arguments = args
	tool := s.mcpServer.GetTool(name)
	if tool == nil {
		t.Fatalf("tool %s not registered", name)
	}
	res, err := tool.Handler(context.Background(), req)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	text := res.Content[0].(mcpapi.TextContent).Text
	var env intelligence.ToolEnvelope
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatalf("%s result is not a {result,_meta} envelope: %v\n%s", name, err, text)
	}
	return env
}

// OKF-27TJ9XVBF6DY REQ-401: every intelligence tool declares its operation
// parameters plus the text/query aliases, and is annotated read-only.
func TestIntelligenceTools_TypedSchemas(t *testing.T) {
	s, _ := metaServer(t)
	for _, spec := range intelligence.ToolSpecs() {
		tool := s.mcpServer.GetTool(spec.Name)
		if tool == nil {
			t.Fatalf("%s not registered", spec.Name)
		}
		props := tool.Tool.InputSchema.Properties
		for _, p := range spec.Params {
			prop, ok := props[p.Name].(map[string]any)
			if !ok {
				t.Fatalf("%s does not declare %q: %v", spec.Name, p.Name, props)
			}
			if prop["type"] != p.Type {
				t.Errorf("%s.%s type = %v, want %s", spec.Name, p.Name, prop["type"], p.Type)
			}
		}
		for _, alias := range []string{"text", "query"} {
			if _, ok := props[alias]; !ok {
				t.Errorf("%s lacks alias %q", spec.Name, alias)
			}
		}
		if a := tool.Tool.Annotations; a.ReadOnlyHint == nil || !*a.ReadOnlyHint || a.DestructiveHint == nil || *a.DestructiveHint {
			t.Errorf("%s must be annotated read-only and non-destructive", spec.Name)
		}
	}
	blast := s.mcpServer.GetTool("get_blast_radius").Tool.InputSchema.Properties
	for _, want := range []string{"target", "depth"} {
		if _, ok := blast[want]; !ok {
			t.Errorf("get_blast_radius lacks %q", want)
		}
	}
	if risk, _ := s.mcpServer.GetTool("get_risk").Tool.InputSchema.Properties["targets"].(map[string]any); risk["type"] != "array" {
		t.Errorf("get_risk targets must be an array: %v", risk)
	}
}

// OKF-27TJ9XVBF6DY REQ-402–REQ-404.
func TestIntelligenceTools_EnvelopeAliasesAndIgnoredArguments(t *testing.T) {
	s, root := metaServer(t)
	head, _ := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()

	byTarget := callEnvelope(t, s, "get_blast_radius", map[string]any{"target": "Used"})
	byText := callEnvelope(t, s, "get_blast_radius", map[string]any{"text": "Used"})
	byQuery := callEnvelope(t, s, "get_blast_radius", map[string]any{"query": "Used", "bogus": 1, "another": "x"})
	if string(byTarget.Result.Data) != string(byText.Result.Data) || string(byText.Result.Data) != string(byQuery.Result.Data) {
		t.Fatalf("text/query must alias the primary argument:\n%s\n%s\n%s", byTarget.Result.Data, byText.Result.Data, byQuery.Result.Data)
	}
	var blast intelligence.BlastResult
	_ = json.Unmarshal(byTarget.Result.Data, &blast)
	if len(blast.Dependents) != 1 || blast.Dependents[0].Name != "Entry" {
		t.Fatalf("blast result = %+v", blast)
	}

	m := byQuery.Meta
	if m.LiveHead != string(head[:len(head)-1]) {
		t.Errorf("live_head = %q, want %q", m.LiveHead, head)
	}
	if m.IndexedRevision == "" || m.Stale {
		t.Errorf("fresh index: indexed_revision=%q stale=%v", m.IndexedRevision, m.Stale)
	}
	if m.EvidenceBasis != intelligence.BasisLiveGraph || m.TimingMS < 0 || m.IndexAgeSeconds < 0 {
		t.Errorf("meta = %+v", m)
	}
	if len(m.IgnoredArguments) != 2 || m.IgnoredArguments[0] != "another" || m.IgnoredArguments[1] != "bogus" {
		t.Errorf("ignored_arguments = %v, want [another bogus]", m.IgnoredArguments)
	}
	if len(byTarget.Meta.IgnoredArguments) != 0 {
		t.Errorf("declared arguments reported as ignored: %v", byTarget.Meta.IgnoredArguments)
	}

	// A new commit makes the indexed snapshot stale.
	if err := os.WriteFile(filepath.Join(root, "b.go"), []byte("package p\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	metaGit(t, root, "add", ".")
	metaGit(t, root, "commit", "-m", "more")
	if stale := callEnvelope(t, s, "get_symbol", map[string]any{"query": "Used"}).Meta; !stale.Stale || stale.EvidenceBasis != intelligence.BasisSnapshot {
		t.Errorf("after a new commit meta = %+v, want stale snapshot evidence", stale)
	}

	// get_change_risk accepts structured selectors and the pyra risk syntax.
	env := callEnvelope(t, s, "get_change_risk", map[string]any{"mode": "commit", "ref": "HEAD"})
	if env.Meta.EvidenceBasis != intelligence.BasisLiveGit || len(env.Result.Data) == 0 {
		t.Fatalf("change risk envelope = %+v", env.Meta)
	}
	var rep struct {
		Ref string `json:"ref"`
	}
	_ = json.Unmarshal(env.Result.Data, &rep)
	if rep.Ref != "HEAD" {
		t.Errorf("commit selector ref = %q", rep.Ref)
	}
}

func TestToolSpecRequestMapping(t *testing.T) {
	spec, _ := intelligence.ToolSpecByName("get_change_risk")
	req, _ := spec.Request(map[string]any{"ref": "a..b"})
	if req.Selector == nil || *req.Selector != (intelligence.ChangeSelector{Mode: intelligence.ChangeModeRange, Base: "a", Head: "b"}) {
		t.Fatalf("ref syntax selector = %+v", req.Selector)
	}
	req, _ = spec.Request(map[string]any{"base": "a", "head": "b"})
	if req.Selector.Mode != intelligence.ChangeModeRange {
		t.Fatalf("base/head selector = %+v", req.Selector)
	}
	req, _ = spec.Request(map[string]any{})
	if req.Selector.Mode != intelligence.ChangeModeStaged {
		t.Fatalf("default selector = %+v", req.Selector)
	}

	spec, _ = intelligence.ToolSpecByName("get_risk")
	req, _ = spec.Request(map[string]any{"targets": []any{"b.go", " a.go "}})
	if len(req.Targets) != 2 || req.Targets[1] != "a.go" {
		t.Fatalf("targets = %v", req.Targets)
	}
	req, _ = spec.Request(map[string]any{"targets": "x.go, y.go"})
	if len(req.Targets) != 2 {
		t.Fatalf("comma-separated targets = %v", req.Targets)
	}

	spec, _ = intelligence.ToolSpecByName("get_execution_flows")
	req, _ = spec.Request(map[string]any{"entries": []any{"main"}, "depth": float64(3), "limit": float64(5)})
	if len(req.Targets) != 1 || req.Limits.MaxDepth != 3 || req.Page.Limit != 5 {
		t.Fatalf("flows request = %+v", req)
	}

	spec, _ = intelligence.ToolSpecByName("get_dependency_path")
	req, _ = spec.Request(map[string]any{"from": "A", "to": "B"})
	if req.From != "A" || req.To != "B" {
		t.Fatalf("path request = %+v", req)
	}
}
