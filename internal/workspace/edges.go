package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/chasedputnam/pyra/internal/contracts"
	"github.com/chasedputnam/pyra/internal/gitexec"
	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/safepath"
	"github.com/chasedputnam/pyra/internal/statepath"
)

// This file builds the workspace's cross-repository edges from contracts and
// package manifests (OKF-9S2QKMXCJ897 Requirement 3) and persists them under
// the workspace's Pyra-owned intelligence directory, never a Canon root.

// Edge kinds.
const (
	EdgeHTTP    = "http"
	EdgePackage = "package"
)

// EdgeSchemaVersion versions contracts.json and edges.json.
const EdgeSchemaVersion = 1

// EdgeEvidence cites one source line behind an edge.
type EdgeEvidence struct {
	Repository string `json:"repository"`
	File       string `json:"file"`
	Line       int    `json:"line"`
	Detail     string `json:"detail,omitempty"`
}

// ContractsFile is .pyra/intelligence/workspace/contracts.json.
type ContractsFile struct {
	SchemaVersion  int                    `json:"schema_version"`
	RevisionByRepo map[string]string      `json:"revision_by_repo"`
	Contracts      []contracts.Contract   `json:"contracts"`
	Links          []contracts.Link       `json:"links"`
	Packages       []contracts.Package    `json:"packages,omitempty"`
	Dependencies   []contracts.Dependency `json:"dependencies,omitempty"`
	Diagnostics    []string               `json:"diagnostics,omitempty"`
}

// EdgesFile is .pyra/intelligence/workspace/edges.json.
type EdgesFile struct {
	SchemaVersion int       `json:"schema_version"`
	Edges         []Edge    `json:"edges"`
	Failures      []Failure `json:"failures,omitempty"`
}

// BuildResult is the output of BuildEdges.
type BuildResult struct {
	Contracts ContractsFile
	Edges     EdgesFile
}

// DataDir is the directory holding the workspace's derived edge data.
func DataDir(root string) string {
	return statepath.Intelligence(root, "workspace")
}

// BuildEdges extracts contracts and package manifests from every member with
// bounded concurrency, links them, and converts the links and package
// dependencies into repository edges. A member that is missing or fails
// extraction becomes a Failure; the rest still link (REQ-504).
func BuildEdges(ctx context.Context, m Manifest, concurrency int) (BuildResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	repos := append([]RepositoryConfig(nil), m.Repositories...)
	sort.Slice(repos, func(i, j int) bool { return repos[i].Identity.Name < repos[j].Identity.Name })
	if concurrency < 1 {
		concurrency = 1
	}
	type memberResult struct {
		name string
		res  contracts.Result
		rev  string
		err  error
	}
	results := make([]memberResult, len(repos))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i, rc := range repos {
		i, rc := i, rc
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			r := memberResult{name: rc.Identity.Name}
			if st, err := os.Stat(rc.Path); err != nil || !st.IsDir() {
				r.err = fmt.Errorf("member unavailable: %s", rc.Path)
			} else {
				r.res, r.err = contracts.ExtractMember(ctx, rc.Identity.Name, rc.Path)
				r.rev = memberRevision(rc.Path)
			}
			results[i] = r
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return BuildResult{}, err
	}
	cf := ContractsFile{SchemaVersion: EdgeSchemaVersion, RevisionByRepo: map[string]string{}, Contracts: []contracts.Contract{}}
	ef := EdgesFile{SchemaVersion: EdgeSchemaVersion, Edges: []Edge{}}
	for _, r := range results {
		if r.err != nil {
			ef.Failures = append(ef.Failures, Failure{Repository: r.name, Operation: intelligence.OperationRefresh, Error: r.err.Error()})
			continue
		}
		cf.RevisionByRepo[r.name] = r.rev
		cf.Contracts = append(cf.Contracts, r.res.Contracts...)
		cf.Packages = append(cf.Packages, r.res.Packages...)
		cf.Dependencies = append(cf.Dependencies, r.res.Dependencies...)
		for _, d := range r.res.Diagnostics {
			cf.Diagnostics = append(cf.Diagnostics, r.name+": "+d)
		}
	}
	contracts.SortContracts(cf.Contracts)
	var providers, consumers []contracts.Contract
	for _, c := range cf.Contracts {
		if c.Role == contracts.RoleProvider {
			providers = append(providers, c)
		} else {
			consumers = append(consumers, c)
		}
	}
	cf.Links = contracts.LinkAll(providers, consumers, m.ServiceBases)
	ef.Edges = edgesFrom(m, cf)
	return BuildResult{Contracts: cf, Edges: ef}, nil
}

// edgesFrom aggregates links (consumer → provider) and package dependencies
// (dependent → owner) into one edge per (from, to, kind).
func edgesFrom(m Manifest, cf ContractsFile) []Edge {
	type key struct{ from, to, kind string }
	agg := map[key]*Edge{}
	add := func(k key, ev EdgeEvidence, exact bool, symbol string) {
		e := agg[k]
		if e == nil {
			e = &Edge{FromRepository: k.from, From: k.from, ToRepository: k.to, Resolved: true, Kind: k.kind, Match: contracts.MatchCandidate}
			if k.kind == EdgePackage {
				e.Match = contracts.MatchExact
				e.Package = symbol
			} else {
				e.Symbol = symbol
			}
			agg[k] = e
		}
		if exact {
			e.Match = contracts.MatchExact
		}
		e.Evidence = append(e.Evidence, ev)
	}
	for _, l := range cf.Links {
		if l.Consumer.Repo == l.Provider.Repo {
			continue
		}
		detail := fmt.Sprintf("%s %s → %s:%d (%s)", l.Consumer.Method, l.Consumer.Path, l.Provider.File, l.Provider.Line, l.Match)
		add(key{l.Consumer.Repo, l.Provider.Repo, EdgeHTTP}, EdgeEvidence{Repository: l.Consumer.Repo, File: l.Consumer.File, Line: l.Consumer.Line, Detail: detail}, l.Match == contracts.MatchExact, l.Provider.ID)
	}
	owners := map[string][]string{} // ecosystem\x00name → repos
	for _, p := range cf.Packages {
		k := p.Ecosystem + "\x00" + p.Name
		owners[k] = appendUnique(owners[k], p.Repo)
	}
	for _, mp := range m.Mappings {
		for _, n := range []string{mp.Package, mp.Module} {
			if n != "" {
				owners["*\x00"+n] = appendUnique(owners["*\x00"+n], mp.Repository)
			}
		}
	}
	for _, d := range cf.Dependencies {
		repos := append(append([]string(nil), owners[d.Ecosystem+"\x00"+d.Name]...), owners["*\x00"+d.Name]...)
		sort.Strings(repos)
		for _, to := range uniqueStrings(repos) {
			if to == d.Repo {
				continue
			}
			add(key{d.Repo, to, EdgePackage}, EdgeEvidence{Repository: d.Repo, File: d.File, Line: d.Line, Detail: d.Ecosystem + " dependency " + d.Name}, true, d.Name)
		}
	}
	out := make([]Edge, 0, len(agg))
	for _, e := range agg {
		sort.Slice(e.Evidence, func(i, j int) bool {
			a, b := e.Evidence[i], e.Evidence[j]
			if a.File != b.File {
				return a.File < b.File
			}
			if a.Line != b.Line {
				return a.Line < b.Line
			}
			return a.Detail < b.Detail
		})
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.FromRepository != b.FromRepository {
			return a.FromRepository < b.FromRepository
		}
		if a.ToRepository != b.ToRepository {
			return a.ToRepository < b.ToRepository
		}
		return a.Kind < b.Kind
	})
	return out
}

func appendUnique(s []string, v string) []string {
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}

func uniqueStrings(s []string) []string {
	var out []string
	for i, v := range s {
		if i == 0 || v != s[i-1] {
			out = append(out, v)
		}
	}
	return out
}

func memberRevision(path string) string {
	out, err := gitexec.Runner{Dir: path}.Output("rev-parse", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// SaveEdges writes contracts.json and edges.json atomically under the
// workspace's Pyra-owned intelligence directory (REQ-305, REQ-306).
func SaveEdges(root string, r BuildResult) error {
	dir := DataDir(root)
	for name, v := range map[string]any{"contracts.json": r.Contracts, "edges.json": r.Edges} {
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return err
		}
		if err := safepath.AtomicWrite(statepath.Confine(root), filepath.Join(dir, name), append(b, '\n'), 0600, 0700); err != nil {
			return err
		}
	}
	return nil
}

// ErrNoEdges reports that no persisted edge data exists.
var ErrNoEdges = errors.New("workspace edges not built")

// LoadEdges reads the persisted edge data.
func LoadEdges(root string) (BuildResult, error) {
	var r BuildResult
	for name, v := range map[string]any{"contracts.json": &r.Contracts, "edges.json": &r.Edges} {
		b, err := os.ReadFile(filepath.Join(DataDir(root), name))
		if err != nil {
			if os.IsNotExist(err) {
				return BuildResult{}, ErrNoEdges
			}
			return BuildResult{}, err
		}
		if err := json.Unmarshal(b, v); err != nil {
			return BuildResult{}, fmt.Errorf("corrupt %s: %w", name, err)
		}
	}
	if r.Contracts.SchemaVersion != EdgeSchemaVersion || r.Edges.SchemaVersion != EdgeSchemaVersion {
		return BuildResult{}, fmt.Errorf("unsupported workspace edge schema")
	}
	return r, nil
}

// EnsureEdges loads persisted edges, or builds and saves them when absent,
// corrupt, or rebuild is set. warning is set when corrupt data was replaced.
func EnsureEdges(ctx context.Context, m Manifest, rebuild bool) (r BuildResult, warning string, err error) {
	if !rebuild {
		r, err = LoadEdges(m.Root)
		if err == nil {
			return r, "", nil
		}
		if !errors.Is(err, ErrNoEdges) {
			warning = "rebuilt workspace edges: " + err.Error()
		}
	}
	r, err = BuildEdges(ctx, m, 4)
	if err != nil {
		return BuildResult{}, warning, err
	}
	return r, warning, SaveEdges(m.Root, r)
}
