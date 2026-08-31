package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chasedputnam/pyra/internal/intelligence"
)

type testRepo struct {
	active, max atomic.Int32
	fail        bool
}

func (r *testRepo) Refresh(context.Context, intelligence.RefreshRequest) (intelligence.RefreshResult, error) {
	n := r.active.Add(1)
	for {
		m := r.max.Load()
		if n <= m || r.max.CompareAndSwap(m, n) {
			break
		}
	}
	defer r.active.Add(-1)
	time.Sleep(time.Millisecond)
	if r.fail {
		return intelligence.RefreshResult{}, errors.New("offline")
	}
	return intelligence.RefreshResult{Updated: 1}, nil
}
func (r *testRepo) Query(context.Context, intelligence.QueryRequest) (intelligence.QueryResult, error) {
	return intelligence.QueryResult{Items: []intelligence.QueryItem{{ID: "x", Score: 1}}}, nil
}
func (*testRepo) Mutate(context.Context, intelligence.MutateRequest) (intelligence.MutateResult, error) {
	return intelligence.MutateResult{}, nil
}
func (*testRepo) Status(context.Context, intelligence.StatusRequest) (intelligence.StatusResult, error) {
	return intelligence.StatusResult{}, nil
}

func TestManifestMembershipIsolation(t *testing.T) {
	root := t.TempDir()
	member := filepath.Join(root, "member")
	if err := os.Mkdir(member, 0755); err != nil {
		t.Fatal(err)
	}
	m, err := NewManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Add("one", member); err != nil {
		t.Fatal(err)
	}
	if err = m.Add("duplicate", member); !errors.Is(err, ErrDuplicateIdentity) {
		t.Fatalf("duplicate: %v", err)
	}
	r := m.Repositories[0]
	if r.SnapshotRoot == r.AuthorityRoot || filepath.Dir(r.SnapshotRoot) == r.Path {
		t.Fatal("roots not isolated")
	}
	if err = m.Remove("one"); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(member); err != nil {
		t.Fatal(err)
	}
}
func TestFederationBoundedAndAttributed(t *testing.T) {
	rs := []*testRepo{{}, {fail: true}, {}}
	members := make([]Member, 3)
	for i, r := range rs {
		members[i] = Member{Config: RepositoryConfig{Identity: RepositoryIdentity{Name: string(rune('a' + i))}}, Backend: r}
	}
	out := Federation{Members: members, Concurrency: 2}.Refresh(context.Background())
	if len(out.Failures) != 1 || out.Failures[0].Repository != "b" {
		t.Fatalf("failures: %#v", out.Failures)
	}
	for _, r := range rs {
		if r.max.Load() > 2 {
			t.Fatal("concurrency exceeded")
		}
	}
}
func TestAmbiguousEdgeAndCycle(t *testing.T) {
	m := Manifest{Mappings: []PackageMapping{{Package: "p", Repository: "a"}, {Package: "p", Repository: "b"}}}
	if e := m.ResolveEdge("c", "p", "", ""); !e.Ambiguous || e.Resolved {
		t.Fatal(e)
	}
	a := m.Analyze([]Edge{{FromRepository: "a", ToRepository: "b", Resolved: true}, {FromRepository: "b", ToRepository: "a", Resolved: true}})
	if len(a.Cycles) != 1 {
		t.Fatal(a.Cycles)
	}
}
