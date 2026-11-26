package intelengine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/testkit"
)

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, root string, args ...string) {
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

func repo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	git(t, root, "init")
	write(t, root, "a.go", "package p\n\nfunc Entry() { Used() }\n\nfunc Used() {}\n")
	git(t, root, "add", ".")
	git(t, root, "commit", "-m", "seed")
	return root
}

// OKF-7A7VSFGH6Q3B: the graph and history are cached per repository state and
// rebuilt when the revision changes.
func TestEngine_CacheInvalidatesOnNewRevision(t *testing.T) {
	root := repo(t)
	e := New(root)
	ctx := context.Background()
	g1, _, _, _, err := e.load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	g2, _, _, _, _ := e.load(ctx)
	if g1 != g2 {
		t.Fatal("unchanged repository state must reuse the cached graph")
	}
	before, _ := e.BlastRadius(ctx, intelligence.BlastRequest{Target: "Used", Depth: 1})

	write(t, root, "b.go", "package p\n\nfunc More() { Used() }\n")
	git(t, root, "add", ".")
	git(t, root, "commit", "-m", "more")
	g3, _, _, _, _ := e.load(ctx)
	if g3 == g1 {
		t.Fatal("a new revision must rebuild the graph")
	}
	after, _ := e.BlastRadius(ctx, intelligence.BlastRequest{Target: "Used", Depth: 1})
	if len(after.Dependents) != len(before.Dependents)+1 {
		t.Fatalf("dependents before=%d after=%d, want one more", len(before.Dependents), len(after.Dependents))
	}
}

// OKF-27TJ9XVBF6DY REQ-103: without git history change risk degrades to
// diff-only metrics with the ranking unavailable instead of failing.
func TestEngine_ChangeRiskDegradesWithoutGit(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.go", "package p\n")
	raw, err := New(root).ChangeRisk(context.Background(), intelligence.ChangeSelector{})
	if err != nil {
		t.Fatalf("no-git change risk must not fail: %v", err)
	}
	var rep struct {
		RankKnown bool   `json:"rank_known"`
		Priority  string `json:"priority"`
		Ref       string `json:"ref"`
	}
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.RankKnown || rep.Priority != "" || rep.Ref != "staged" {
		t.Fatalf("degraded report = %+v", rep)
	}
}

func TestEngine_InvalidSelectors(t *testing.T) {
	e := New(t.TempDir())
	for _, sel := range []intelligence.ChangeSelector{
		{Mode: intelligence.ChangeModeCommit},
		{Mode: intelligence.ChangeModeRange, Base: "a"},
		{Mode: "bogus"},
	} {
		if _, err := e.ChangeRisk(context.Background(), sel); err == nil {
			t.Errorf("selector %+v must be rejected", sel)
		}
	}
}

// Selectors reach git argument lists from MCP and HTTP callers; option-shaped
// or multi-revision values must be rejected before any git call runs.
func TestEngine_SelectorsCannotInjectGitOptions(t *testing.T) {
	root := repo(t)
	sink := filepath.Join(t.TempDir(), "written-by-git")
	e := New(root)
	bad := []intelligence.ChangeSelector{
		{Mode: intelligence.ChangeModeCommit, Ref: "--output=" + sink},
		{Mode: intelligence.ChangeModeCommit, Ref: "-p"},
		{Mode: intelligence.ChangeModeCommit, Ref: "HEAD --output=" + sink},
		{Mode: intelligence.ChangeModeCommit, Ref: "HEAD\n--output=" + sink},
		{Mode: intelligence.ChangeModeCommit, Ref: "a..b"},
		{Mode: intelligence.ChangeModeRange, Base: "--output=" + sink, Head: "HEAD"},
		{Mode: intelligence.ChangeModeRange, Base: "HEAD", Head: "--output=" + sink},
		{Mode: intelligence.ChangeModeRange, Base: "HEAD~1..x", Head: "HEAD"},
	}
	for _, sel := range bad {
		_, err := e.ChangeRisk(context.Background(), sel)
		var ie *intelligence.Error
		if !errors.As(err, &ie) || ie.Code != "invalid_request" {
			t.Errorf("selector %+v: err = %v, want invalid_request", sel, err)
		}
	}
	if _, err := os.Stat(sink); !os.IsNotExist(err) {
		t.Fatalf("git wrote %s through an injected option", sink)
	}
	if _, err := e.ChangeRisk(context.Background(), intelligence.ChangeSelector{Mode: intelligence.ChangeModeCommit, Ref: "HEAD"}); err != nil {
		t.Fatalf("a plain revision must be accepted: %v", err)
	}
	if _, err := e.ChangeRisk(context.Background(), intelligence.ChangeSelector{Mode: intelligence.ChangeModeRange, Base: "HEAD", Head: "HEAD"}); err != nil {
		t.Fatalf("a plain range must be accepted: %v", err)
	}
}

func TestEngine_TargetRiskDefaultsToHotspots(t *testing.T) {
	root := repo(t)
	risks, err := New(root).TargetRisk(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range risks {
		if !r.Resolved {
			t.Fatalf("default hotspot targets must resolve: %+v", r)
		}
	}
	none, err := New(t.TempDir()).TargetRisk(context.Background(), nil)
	if err != nil || len(none) != 0 {
		t.Fatalf("no git history: risks=%v err=%v", none, err)
	}
}

// OKF-27TJ9XVBF6DY REQ-704/REQ-705: operations are deterministic and offline.
func TestEngine_DeterministicAndOffline(t *testing.T) {
	root := repo(t)
	testkit.WithNoNetwork(t)
	ctx := context.Background()
	marshal := func(v any, err error) []byte {
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(v)
		return b
	}
	testkit.AssertDeterministic(t, func() []byte { return marshal(New(root).ChangeRisk(ctx, intelligence.ChangeSelector{})) })
	testkit.AssertDeterministic(t, func() []byte { return marshal(New(root).TargetRisk(ctx, []string{"a.go", "."})) })
	testkit.AssertDeterministic(t, func() []byte {
		return marshal(New(root).BlastRadius(ctx, intelligence.BlastRequest{Target: "Used"}))
	})
	testkit.AssertDeterministic(t, func() []byte {
		return marshal(New(root).DependencyPath(ctx, intelligence.PathRequest{From: "Entry", To: "Used"}))
	})
	testkit.AssertDeterministic(t, func() []byte { return marshal(New(root).ExecutionFlows(ctx, intelligence.FlowsRequest{})) })
}
