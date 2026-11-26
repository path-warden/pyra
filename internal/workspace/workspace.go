// Package workspace manages bounded, isolated multi-repository intelligence.
package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/safepath"
	"github.com/chasedputnam/pyra/internal/statepath"
)

var (
	ErrDuplicateIdentity = errors.New("duplicate repository identity")
	ErrPathEscape        = errors.New("repository path escapes workspace root")
	ErrSymlink           = errors.New("repository path contains an unsafe symlink")
	ErrInvalidManifest   = errors.New("invalid workspace manifest")
)

type RepositoryIdentity struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	CanonicalPath string `json:"canonical_path"`
}
type RepositoryConfig struct {
	Identity      RepositoryIdentity `json:"identity"`
	Path          string             `json:"path"`
	SnapshotRoot  string             `json:"snapshot_root"`
	AuthorityRoot string             `json:"authority_root"`
}
type PackageMapping struct {
	Package    string `json:"package,omitempty"`
	Module     string `json:"module,omitempty"`
	Repository string `json:"repository"`
}
type WorkspaceRules struct {
	Allowed   []string `json:"allowed,omitempty"`
	Forbidden []string `json:"forbidden,omitempty"`
}
type ExternalConsumer struct {
	Name    string `json:"name,omitempty"`
	Package string `json:"package,omitempty"`
	Symbol  string `json:"symbol,omitempty"`
}
type Manifest struct {
	Version           int                `json:"version"`
	Root              string             `json:"root"`
	Repositories      []RepositoryConfig `json:"repositories"`
	Mappings          []PackageMapping   `json:"mappings,omitempty"`
	Rules             WorkspaceRules     `json:"rules,omitempty"`
	ExternalConsumers []ExternalConsumer `json:"external_consumers,omitempty"`
	// ServiceBases lists, per provider repository, path prefixes consumers
	// use to reach it (for example a gateway mount). A consumer path that
	// matches a provider only after stripping one is linked as a candidate.
	ServiceBases map[string][]string `json:"service_bases,omitempty"`
}

func NewManifest(root string) (Manifest, error) {
	canon, err := canonicalRoot(root)
	if err != nil {
		return Manifest{}, err
	}
	return Manifest{Version: 1, Root: canon}, nil
}
func Load(path string) (Manifest, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err = json.Unmarshal(b, &m); err != nil {
		return Manifest{}, err
	}
	if err = m.Validate(); err != nil {
		return Manifest{}, err
	}
	return m, nil
}
func (m Manifest) Save(path string) error {
	if err := m.Validate(); err != nil {
		return err
	}
	a, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	a = resolveExistingPrefix(a)
	// The manifest is state: it may live under PYRA_STATE_DIR, outside the
	// workspace root (REQ-701), and is then confined to the state directory.
	confine := m.Root
	if dir := resolveExistingPrefix(statepath.Dir(m.Root)); isWithin(dir, a) {
		confine = statepath.Confine(m.Root)
	} else if !isWithin(m.Root, a) {
		return ErrPathEscape
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return safepath.AtomicWrite(confine, a, b, 0600, 0700)
}
func (m Manifest) Validate() error {
	root, err := canonicalRoot(m.Root)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for i := range m.Repositories {
		c := &m.Repositories[i]
		if c.Identity.Name == "" {
			return fmt.Errorf("%w: repository name is empty", ErrInvalidManifest)
		}
		p, err := confinedPath(root, c.Path)
		if errors.Is(err, os.ErrNotExist) {
			// An unavailable member stays configured so the rest of the
			// workspace keeps working (OKF-1S8PK4X03JRA REQ-1004); it is
			// still confined lexically to the root.
			p, err = lexicallyConfined(root, c.Path)
		}
		if err != nil {
			return err
		}
		c.Path = p
		if c.Identity.CanonicalPath != "" && c.Identity.CanonicalPath != p {
			return fmt.Errorf("%w: canonical path changed", ErrInvalidManifest)
		}
		c.Identity.CanonicalPath = p
		if c.Identity.ID == "" {
			c.Identity.ID = identityFor(p)
		}
		if seen[c.Identity.ID] {
			return ErrDuplicateIdentity
		}
		seen[c.Identity.ID] = true
	}
	return nil
}

// AddRepository and RemoveRepository are the membership-oriented names used by
// callers; they deliberately only alter the manifest.
func (m Manifest) AllowedEdge(from, to string) bool       { return m.allowed(from, to) }
func (m *Manifest) AddRepository(name, path string) error { return m.Add(name, path) }
func (m *Manifest) RemoveRepository(name string) error    { return m.Remove(name) }
func (m *Manifest) RefreshMembership() error              { return m.Refresh() }

type FederatedItem struct {
	Repository string                 `json:"repository"`
	Item       intelligence.QueryItem `json:"item"`
}
type QueryReport struct {
	Items    []FederatedItem `json:"items,omitempty"`
	Failures []Failure       `json:"failures,omitempty"`
}

func (f Federation) Query(ctx context.Context, req intelligence.QueryRequest) QueryReport {
	members := append([]Member(nil), f.Members...)
	sort.Slice(members, func(i, j int) bool { return members[i].Config.Identity.Name < members[j].Config.Identity.Name })
	n := f.Concurrency
	if n < 1 {
		n = 1
	}
	if n > len(members) {
		n = len(members)
	}
	out := QueryReport{}
	if n == 0 {
		return out
	}
	sem := make(chan struct{}, n)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, m := range members {
		m := m
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				mu.Lock()
				out.Failures = append(out.Failures, Failure{m.Config.Identity.Name, intelligence.OperationQuery, ctx.Err().Error()})
				mu.Unlock()
				return
			}
			defer func() { <-sem }()
			if m.Backend == nil {
				mu.Lock()
				out.Failures = append(out.Failures, Failure{m.Config.Identity.Name, intelligence.OperationQuery, "nil repository"})
				mu.Unlock()
				return
			}
			r, e := m.Backend.Query(ctx, req)
			mu.Lock()
			if e != nil {
				out.Failures = append(out.Failures, Failure{m.Config.Identity.Name, intelligence.OperationQuery, e.Error()})
			} else {
				for _, item := range r.Items {
					out.Items = append(out.Items, FederatedItem{Repository: m.Config.Identity.Name, Item: item})
				}
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	sort.Slice(out.Items, func(i, j int) bool {
		a, b := out.Items[i], out.Items[j]
		if a.Item.Score != b.Item.Score {
			return a.Item.Score > b.Item.Score
		}
		if a.Repository != b.Repository {
			return a.Repository < b.Repository
		}
		return a.Item.ID < b.Item.ID
	})
	sort.Slice(out.Failures, func(i, j int) bool { return out.Failures[i].Repository < out.Failures[j].Repository })
	return out
}
func identityFor(path string) string {
	h := sha256.Sum256([]byte(path))
	return hex.EncodeToString(h[:])
}
func canonicalRoot(p string) (string, error) {
	a, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	c, err := filepath.EvalSymlinks(a)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(c)
	if err != nil || !st.IsDir() {
		if err != nil {
			return "", err
		}
		return "", fmt.Errorf("%w: root is not a directory", ErrInvalidManifest)
	}
	return filepath.Clean(c), nil
}

// resolveExistingPrefix resolves symlinks in the longest existing ancestor of
// the absolute path p and re-appends the remaining, not-yet-existing elements,
// so a path through a symlinked prefix compares correctly with a canonical root.
func resolveExistingPrefix(p string) string {
	existing, rest := filepath.Clean(p), ""
	for {
		if real, err := filepath.EvalSymlinks(existing); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return filepath.Clean(p)
		}
		rest = filepath.Join(filepath.Base(existing), rest)
		existing = parent
	}
}

func confinedPath(root, p string) (string, error) {
	if p == "" {
		return "", fmt.Errorf("%w: empty path", ErrInvalidManifest)
	}
	candidate := p
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(root, candidate)
	}
	a, err := filepath.Abs(candidate)
	if err != nil {
		return "", err
	}
	// Resolve symlinks in the parent (for example macOS /var → /private/var) so
	// an absolute path under the canonical root is not misread as an escape.
	// The final element is still checked separately below for symlink escapes.
	a = filepath.Join(resolveExistingPrefix(filepath.Dir(a)), filepath.Base(a))
	rel, err := filepath.Rel(root, a)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", ErrPathEscape
	}
	c, err := filepath.EvalSymlinks(a)
	if err != nil {
		return "", err
	}
	rel, err = filepath.Rel(root, c)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", ErrSymlink
	}
	st, err := os.Stat(c)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("%w: not a directory", ErrInvalidManifest)
	}
	return filepath.Clean(c), nil
}

// lexicallyConfined cleans p against root without touching the filesystem and
// rejects paths that leave root.
func lexicallyConfined(root, p string) (string, error) {
	if p == "" {
		return "", fmt.Errorf("%w: empty path", ErrInvalidManifest)
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	p = filepath.Join(resolveExistingPrefix(filepath.Dir(filepath.Clean(p))), filepath.Base(p))
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", ErrPathEscape
	}
	return filepath.Clean(p), nil
}

// Add adds a member without touching its files or intelligence stores.
func (m *Manifest) Add(name, path string) error {
	p, err := confinedPath(m.Root, path)
	if err != nil {
		return err
	}
	id := identityFor(p)
	for _, r := range m.Repositories {
		if r.Identity.ID == id || r.Identity.Name == name || r.Identity.CanonicalPath == p {
			return ErrDuplicateIdentity
		}
	}
	m.Repositories = append(m.Repositories, RepositoryConfig{Identity: RepositoryIdentity{ID: id, Name: name, CanonicalPath: p}, Path: p, SnapshotRoot: filepath.Join(statepath.Dir(m.Root), "workspace", "snapshots", id), AuthorityRoot: filepath.Join(statepath.Dir(m.Root), "workspace", "authority", id)})
	sort.Slice(m.Repositories, func(i, j int) bool { return m.Repositories[i].Identity.Name < m.Repositories[j].Identity.Name })
	return nil
}
func (m *Manifest) Remove(name string) error {
	for i, r := range m.Repositories {
		if r.Identity.Name == name {
			m.Repositories = append(m.Repositories[:i], m.Repositories[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("repository %q not found", name)
}
func (m *Manifest) Refresh() error { return m.Validate() }

// Member is a configured backend. Backend calls are read-only from workspace's perspective.
type Member struct {
	Config  RepositoryConfig
	Backend intelligence.Repository
}
type Failure struct {
	Repository string                 `json:"repository"`
	Operation  intelligence.Operation `json:"operation"`
	Error      string                 `json:"error"`
}
type RefreshReport struct {
	Results  map[string]int `json:"results,omitempty"`
	Failures []Failure      `json:"failures,omitempty"`
}
type Federation struct {
	Members     []Member
	Concurrency int
}

func NewFederation(m Manifest, backends map[string]intelligence.Repository, concurrency int) Federation {
	members := make([]Member, 0, len(m.Repositories))
	for _, c := range m.Repositories {
		members = append(members, Member{Config: c, Backend: backends[c.Identity.Name]})
	}
	return Federation{Members: members, Concurrency: concurrency}
}
func (f Federation) Refresh(ctx context.Context) RefreshReport {
	return f.run(ctx, intelligence.OperationRefresh, func(ctx context.Context, m Member) (int, error) {
		if m.Backend == nil {
			return 0, errors.New("nil repository")
		}
		r, e := m.Backend.Refresh(ctx, intelligence.RefreshRequest{Operation: intelligence.OperationRefresh, Root: m.Config.Path, Full: true})
		return r.Updated, e
	})
}
func (f Federation) run(ctx context.Context, op intelligence.Operation, call func(context.Context, Member) (int, error)) RefreshReport {
	members := append([]Member(nil), f.Members...)
	sort.Slice(members, func(i, j int) bool { return members[i].Config.Identity.Name < members[j].Config.Identity.Name })
	n := f.Concurrency
	if n < 1 {
		n = 1
	}
	if n > len(members) {
		n = len(members)
	}
	out := RefreshReport{Results: map[string]int{}}
	if n == 0 {
		return out
	}
	sem := make(chan struct{}, n)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, m := range members {
		m := m
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				mu.Lock()
				out.Failures = append(out.Failures, Failure{m.Config.Identity.Name, op, ctx.Err().Error()})
				mu.Unlock()
				return
			}
			defer func() { <-sem }()
			v, e := call(ctx, m)
			mu.Lock()
			if e != nil {
				out.Failures = append(out.Failures, Failure{m.Config.Identity.Name, op, e.Error()})
			} else {
				out.Results[m.Config.Identity.Name] = v
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	sort.Slice(out.Failures, func(i, j int) bool { return out.Failures[i].Repository < out.Failures[j].Repository })
	return out
}

type Edge struct {
	FromRepository string `json:"from_repository"`
	From           string `json:"from,omitempty"`
	Package        string `json:"package,omitempty"`
	Module         string `json:"module,omitempty"`
	Symbol         string `json:"symbol,omitempty"`
	ToRepository   string `json:"to_repository,omitempty"`
	Resolved       bool   `json:"resolved"`
	Ambiguous      bool   `json:"ambiguous,omitempty"`
	// Kind is http (a contract link) or package (a manifest dependency).
	Kind string `json:"kind,omitempty"`
	// Match is exact when any supporting link is exact, else candidate.
	Match    string         `json:"match,omitempty"`
	Evidence []EdgeEvidence `json:"evidence,omitempty"`
}
type Analysis struct {
	Edges      []Edge     `json:"edges,omitempty"`
	Cycles     [][]string `json:"cycles,omitempty"`
	Violations []Edge     `json:"violations,omitempty"`
	DeadRoots  []string   `json:"dead_roots,omitempty"`
}

func (m Manifest) ResolveEdge(from, pkg, module, symbol string) Edge {
	e := Edge{FromRepository: from, From: from, Package: pkg, Module: module, Symbol: symbol}
	var hits []string
	for _, x := range m.Mappings {
		if (x.Package == "" || x.Package == pkg) && (x.Module == "" || x.Module == module) {
			hits = append(hits, x.Repository)
		}
	}
	sort.Strings(hits)
	if len(hits) == 1 && hits[0] != from {
		e.ToRepository, e.Resolved = hits[0], true
	} else if len(hits) > 1 {
		e.Ambiguous = true
	}
	return e
}
func (m Manifest) allowed(from, to string) bool {
	for _, x := range m.Rules.Forbidden {
		p := strings.SplitN(x, "->", 2)
		if len(p) == 2 && (p[0] == "*" || p[0] == from) && (p[1] == "*" || p[1] == to) {
			return false
		}
	}
	if len(m.Rules.Allowed) == 0 {
		return true
	}
	for _, x := range m.Rules.Allowed {
		p := strings.SplitN(x, "->", 2)
		if len(p) == 2 && p[0] == from && p[1] == to {
			return true
		}
	}
	return false
}
func (m Manifest) Analyze(edges []Edge) Analysis {
	a := Analysis{Edges: append([]Edge(nil), edges...), DeadRoots: make([]string, 0, len(m.ExternalConsumers))}
	for _, x := range m.ExternalConsumers {
		a.DeadRoots = append(a.DeadRoots, x.Name+":"+x.Package+":"+x.Symbol)
	}
	sort.Strings(a.DeadRoots)
	graph := map[string][]string{}
	for _, e := range a.Edges {
		if e.Resolved {
			graph[e.FromRepository] = append(graph[e.FromRepository], e.ToRepository)
			if !m.allowed(e.FromRepository, e.ToRepository) {
				a.Violations = append(a.Violations, e)
			}
		}
	}
	for k := range graph {
		sort.Strings(graph[k])
	}
	a.Cycles = findCycles(graph)
	sort.Slice(a.Violations, func(i, j int) bool { return edgeKey(a.Violations[i]) < edgeKey(a.Violations[j]) })
	return a
}
func edgeKey(e Edge) string {
	return e.FromRepository + "\x00" + e.ToRepository + "\x00" + e.Kind + "\x00" + e.Package + "\x00" + e.Symbol
}
func findCycles(g map[string][]string) [][]string {
	var out [][]string
	seen := map[string]bool{}
	stack := map[string]int{}
	path := []string{}
	var dfs func(string)
	dfs = func(v string) {
		seen[v] = true
		stack[v] = len(path)
		path = append(path, v)
		for _, w := range g[v] {
			if i, ok := stack[w]; ok {
				c := append([]string(nil), path[i:]...)
				c = append(c, w)
				out = append(out, c)
			} else if !seen[w] {
				dfs(w)
			}
		}
		delete(stack, v)
		path = path[:len(path)-1]
	}
	keys := make([]string, 0, len(g))
	for k := range g {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !seen[k] {
			dfs(k)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.Join(out[i], "\x00") < strings.Join(out[j], "\x00") })
	return out
}

// isWithin reports whether child is parent or lies under it.
func isWithin(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
