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
	"time"

	"github.com/chasedputnam/pyra/internal/contracts"
	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/statepath"
)

// This file routes the workspace-capable MCP tools (OKF-9S2QKMXCJ897
// REQ-405, REQ-501–REQ-504): `repo=<member>` runs the tool on that member,
// and `repo=all` computes a cross-repository result from the extracted edges.

// Opener opens a member's intelligence backend (with its analysis engines).
type Opener func(root string) (intelligence.Repository, error)

// ManifestPath is the workspace manifest of root.
func ManifestPath(root string) string {
	return statepath.Intelligence(root, "workspace.json")
}

// RepoAll selects every member.
const RepoAll = "all"

// CallTool handles a workspace-capable tool call that names a `repo`.
// handled=false means the caller should run the single-repository path: the
// tool is not workspace-capable, or `repo` is empty or names this repository.
func CallTool(ctx context.Context, root string, spec intelligence.ToolSpec, args map[string]any, open Opener) (intelligence.ToolEnvelope, bool, error) {
	return CallToolWith(ctx, root, spec, args, open, intelligence.CallOptions{})
}

// CallToolWith is CallTool with the server's call options.
func CallToolWith(ctx context.Context, root string, spec intelligence.ToolSpec, args map[string]any, open Opener, opts intelligence.CallOptions) (intelligence.ToolEnvelope, bool, error) {
	if !spec.Workspace {
		return intelligence.ToolEnvelope{}, false, nil
	}
	repo, _ := args["repo"].(string)
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return intelligence.ToolEnvelope{}, false, nil
	}
	m, err := Load(ManifestPath(root))
	if err != nil {
		if repo == filepath.Base(root) {
			return intelligence.ToolEnvelope{}, false, nil
		}
		if errors.Is(err, os.ErrNotExist) {
			return intelligence.ToolEnvelope{}, true, intelligence.NewError("invalid_request", intelligence.OpQuery, intelligence.ErrInvalidRequest, "repo %q: no workspace is configured (run `pyra workspace create`)", repo)
		}
		return intelligence.ToolEnvelope{}, true, err
	}
	rest := make(map[string]any, len(args))
	for k, v := range args {
		if k != "repo" {
			rest[k] = v
		}
	}
	if repo != RepoAll {
		rc, ok := m.member(repo)
		if !ok {
			return intelligence.ToolEnvelope{}, true, intelligence.NewError("invalid_request", intelligence.OpQuery, intelligence.ErrInvalidRequest, "repo %q is not a workspace member", repo)
		}
		backend, err := open(rc.Path)
		if err != nil {
			return intelligence.ToolEnvelope{}, true, intelligence.NewError("unavailable", intelligence.OpQuery, err, "workspace member %q is unavailable", repo)
		}
		env, err := intelligence.CallToolWith(ctx, backend, rc.Path, spec, rest, opts)
		for i := range env.Result.Items {
			env.Result.Items[i].Repository = repo
		}
		return env, true, inMember(err, repo)
	}
	started := time.Now()
	// --max-index-age covers the index of every member a repo=all call
	// answers about (OKF-GRGF6NN9NVWE REQ-1102).
	if opts.MaxIndexAge > 0 {
		if err := checkMembers(ctx, m, open, opts.MaxIndexAge); err != nil {
			return intelligence.ToolEnvelope{}, true, err
		}
	}
	_, ignored := spec.Request(args)
	var res intelligence.QueryResult
	var data any
	switch spec.Name {
	case "search_codebase":
		res, data = federatedSearch(ctx, m, spec, rest, open)
	case "list_repos":
		res, data = listMembers(m)
	case "get_architecture", "get_conformance":
		built, warning, err := EnsureEdges(ctx, m, false)
		if err != nil {
			return intelligence.ToolEnvelope{}, true, err
		}
		if warning != "" {
			res.Warnings = append(res.Warnings, warning)
		}
		a := m.Analyze(built.Edges.Edges)
		if spec.Name == "get_architecture" {
			for _, e := range a.Edges {
				res.Items = append(res.Items, edgeItem(e, "coupling", 1))
			}
		} else {
			for _, e := range a.Violations {
				res.Items = append(res.Items, edgeItem(e, "violation", 1))
			}
			for i, c := range a.Cycles {
				res.Items = append(res.Items, intelligence.QueryItem{ID: fmt.Sprintf("cycle:%d", i), Title: "Cross-repository cycle", Summary: strings.Join(c, " → "), Repository: c[0], Score: 1, Authority: intelligence.AuthorityInferred, Freshness: intelligence.FreshnessFresh})
			}
		}
		data = map[string]any{"analysis": a, "failures": built.Edges.Failures}
	case "get_blast_radius":
		req, _ := spec.Request(rest)
		target := strings.TrimSpace(req.Text)
		if len(req.Targets) > 0 {
			target = req.Targets[0]
		}
		blast, err := CrossRepoBlast(ctx, m, target, req, open)
		if err != nil {
			return intelligence.ToolEnvelope{}, true, err
		}
		res.Items = blast.items()
		data = blast
	default:
		return intelligence.ToolEnvelope{}, false, nil
	}
	res.Operation = intelligence.OperationQuery
	if raw, err := json.Marshal(data); err == nil {
		res.Data = raw
	}
	limit := 20
	if l, ok := args["limit"].(float64); ok && l > 0 {
		limit = int(l)
	}
	total := len(res.Items)
	// offset windows the result the same way intelligence.CallTool does, so
	// _meta.omitted retry arguments also page cross-repository results
	// (OKF-6XT62SP2VB99 REQ-403).
	res.Page = intelligence.PageInfo{Limit: limit, Total: total}
	if o, ok := args["offset"].(float64); ok {
		classes := spec.ShedClasses(args)
		if intelligence.OnlyData(classes) && total > limit {
			res.Items = res.Items[:limit] // items keep their first window
		}
		res.Page.Returned, res.Page.HasMore = len(res.Items), len(res.Items) < total
		res = intelligence.WindowResult(res, classes, max(int(o), 0), limit)
	} else {
		if total > limit {
			res.Items = res.Items[:limit]
		}
		res.Page.Returned, res.Page.HasMore = len(res.Items), len(res.Items) < total
	}
	res.Provenance = intelligence.Provenance{Source: "workspace", Provider: "builtin", Authority: intelligence.AuthorityInferred, Freshness: intelligence.FreshnessFresh}
	meta := intelligence.ToolMeta{EvidenceBasis: intelligence.BasisWorkspace, IgnoredArguments: ignored}
	if opts.Sources {
		if meta.Sources, err = memberSources(ctx, m, spec, res); err != nil {
			return intelligence.ToolEnvelope{}, true, err
		}
	}
	meta.TimingMS = time.Since(started).Milliseconds()
	return intelligence.ToolEnvelope{Result: res, Meta: meta}, true, nil
}

// checkMembers refuses a repo=all call, in member name order, at the first
// member whose index --max-index-age refuses or that cannot be opened.
func checkMembers(ctx context.Context, m Manifest, open Opener, maxAge int64) error {
	if open == nil {
		open = func(root string) (intelligence.Repository, error) { return intelligence.NewRepository(root) }
	}
	members := append([]RepositoryConfig(nil), m.Repositories...)
	sort.Slice(members, func(i, j int) bool { return members[i].Identity.Name < members[j].Identity.Name })
	for _, r := range members {
		backend, err := open(r.Path)
		if err != nil {
			return &intelligence.IndexTooOldError{Message: fmt.Sprintf("member %s: its index cannot be opened: %v", r.Identity.Name, err), MaxAgeSeconds: maxAge}
		}
		if err := intelligence.CheckIndexAge(ctx, backend, r.Path, maxAge); err != nil {
			return inMember(err, r.Identity.Name)
		}
	}
	return nil
}

// inMember names the member in a --max-index-age refusal.
func inMember(err error, name string) error {
	var old *intelligence.IndexTooOldError
	if errors.As(err, &old) {
		old.Message = "member " + name + ": " + old.Message
	}
	return err
}

// memberSources lists the files a repo=all result cites, member by member
// (OKF-GRGF6NN9NVWE REQ-1101, design 3.10). An evidence entry belongs to the
// member it names, else to its item's member. A federated search answers from
// each member's index; every other repo=all tool reads the members' working
// trees.
func memberSources(ctx context.Context, m Manifest, spec intelligence.ToolSpec, res intelligence.QueryResult) ([]intelligence.SourceRef, error) {
	byMember := map[string]*intelligence.QueryResult{}
	cite := func(member string, item intelligence.QueryItem) {
		if _, ok := m.member(member); !ok {
			return
		}
		if byMember[member] == nil {
			byMember[member] = &intelligence.QueryResult{}
		}
		byMember[member].Items = append(byMember[member].Items, item)
	}
	for _, it := range res.Items {
		cite(it.Repository, intelligence.QueryItem{Path: it.Path, Symbol: it.Symbol})
		for _, ev := range it.Evidence {
			member := it.Repository
			if _, ok := m.member(ev.Repository); ok {
				member = ev.Repository
			}
			cite(member, intelligence.QueryItem{Path: ev.Path, Symbol: ev.Symbol})
		}
	}
	var out []intelligence.SourceRef
	for member, cited := range byMember {
		rc, _ := m.member(member)
		paths := intelligence.CitedPaths(*cited)
		var src []intelligence.SourceRef
		var err error
		if spec.Name == "search_codebase" {
			src, err = intelligence.IndexedSources(ctx, rc.Path, paths)
		} else {
			src, err = intelligence.WorkingTreeSources(rc.Path, "", paths)
		}
		if err != nil {
			return nil, fmt.Errorf("context manifest: member %s: %w", member, err)
		}
		for i := range src {
			src[i].Repository = member
		}
		out = append(out, src...)
	}
	return intelligence.SortSources(out), nil
}

func (m Manifest) member(name string) (RepositoryConfig, bool) {
	for _, r := range m.Repositories {
		if r.Identity.Name == name {
			return r, true
		}
	}
	return RepositoryConfig{}, false
}

func edgeItem(e Edge, kind string, score float64) intelligence.QueryItem {
	item := intelligence.QueryItem{
		ID:         fmt.Sprintf("%s:%s->%s:%s", kind, e.FromRepository, e.ToRepository, e.Kind),
		Title:      e.FromRepository + " → " + e.ToRepository,
		Summary:    fmt.Sprintf("%s edge (%s), %d evidence line(s)", e.Kind, e.Match, len(e.Evidence)),
		Repository: e.FromRepository, Score: score,
		Authority: intelligence.AuthorityInferred, Freshness: intelligence.FreshnessFresh,
	}
	if len(e.Evidence) > 0 {
		item.Path = e.Evidence[0].File
		for _, ev := range e.Evidence {
			item.Evidence = append(item.Evidence, intelligence.Evidence{Kind: intelligence.EvidenceStructural, Authority: intelligence.AuthorityInferred, Freshness: intelligence.FreshnessFresh, Repository: ev.Repository, Path: ev.File, StartLine: ev.Line, EndLine: ev.Line, Quote: ev.Detail})
		}
	}
	return item
}

// federatedSearch runs the tool on every member through Federation.
func federatedSearch(ctx context.Context, m Manifest, spec intelligence.ToolSpec, args map[string]any, open Opener) (intelligence.QueryResult, any) {
	backends := map[string]intelligence.Repository{}
	var failures []Failure
	for _, r := range m.Repositories {
		b, err := open(r.Path)
		if err != nil {
			failures = append(failures, Failure{Repository: r.Identity.Name, Operation: intelligence.OperationQuery, Error: err.Error()})
			continue
		}
		backends[r.Identity.Name] = b
	}
	req, _ := spec.Request(args)
	// A retry's offset windows the merged list afterwards, so each member
	// must return offset+limit entries (as intelligence.CallTool asks its
	// backend for), or later pages come back empty (OKF-6XT62SP2VB99 REQ-403).
	if o, ok := args["offset"].(float64); ok && o > 0 && !intelligence.OnlyData(spec.ShedClasses(args)) {
		window := req.Page.Limit
		if window <= 0 {
			window = 20
		}
		req.Page.Limit = int(o) + window
	}
	rep := NewFederation(m, backends, 4).Query(ctx, req)
	rep.Failures = append(rep.Failures, failures...)
	sort.Slice(rep.Failures, func(i, j int) bool { return rep.Failures[i].Repository < rep.Failures[j].Repository })
	var res intelligence.QueryResult
	for _, it := range rep.Items {
		item := it.Item
		item.Repository = it.Repository
		res.Items = append(res.Items, item)
	}
	for _, f := range rep.Failures {
		res.Warnings = append(res.Warnings, "member "+f.Repository+" unavailable: "+f.Error)
	}
	return res, map[string]any{"failures": rep.Failures}
}

// listMembers lists members with their availability.
func listMembers(m Manifest) (intelligence.QueryResult, any) {
	var res intelligence.QueryResult
	var failures []Failure
	for _, r := range m.Repositories {
		summary := "workspace member; independent snapshot freshness"
		if st, err := os.Stat(r.Path); err != nil || !st.IsDir() {
			summary = "workspace member; unavailable"
			failures = append(failures, Failure{Repository: r.Identity.Name, Operation: intelligence.OperationQuery, Error: "member unavailable"})
		}
		res.Items = append(res.Items, intelligence.QueryItem{ID: "repository:" + r.Identity.ID, Title: r.Identity.Name, Summary: summary, Path: r.Identity.CanonicalPath, Repository: r.Identity.Name, Score: 1, Authority: intelligence.AuthorityInferred, Freshness: intelligence.FreshnessFresh})
	}
	return res, map[string]any{"failures": failures}
}

// CrossConsumer is a consumer in another member linked to an affected provider.
type CrossConsumer struct {
	Repository string             `json:"repository"`
	File       string             `json:"file"`
	Line       int                `json:"line"`
	Contract   string             `json:"contract"`
	Match      string             `json:"match"`
	Provider   contracts.Contract `json:"provider"`
}

// CrossBlast is a cross-repository blast radius (REQ-501).
type CrossBlast struct {
	Target     string                    `json:"target"`
	Repository string                    `json:"repository,omitempty"`
	Resolved   bool                      `json:"resolved"`
	Local      *intelligence.BlastResult `json:"local,omitempty"`
	Providers  []contracts.Contract      `json:"providers"`
	Consumers  []CrossConsumer           `json:"consumers"`
	Failures   []Failure                 `json:"failures,omitempty"`
}

// CrossRepoBlast returns, for a provider target — `member:path`, a
// member-relative file or directory, or an http:: contract id — the member's
// local blast radius and the consumers in other members linked to any
// provider contract in the target or its dependents' files.
func CrossRepoBlast(ctx context.Context, m Manifest, target string, req intelligence.QueryRequest, open Opener) (CrossBlast, error) {
	out := CrossBlast{Target: target, Providers: []contracts.Contract{}, Consumers: []CrossConsumer{}}
	built, _, err := EnsureEdges(ctx, m, false)
	if err != nil {
		return out, err
	}
	out.Failures = built.Edges.Failures
	affected := map[string]map[string]bool{} // repo → files
	addFile := func(repo, file string) {
		if affected[repo] == nil {
			affected[repo] = map[string]bool{}
		}
		affected[repo][filepath.ToSlash(file)] = true
	}
	dirTarget := map[string]string{} // repo → directory prefix
	if strings.HasPrefix(target, "http::") {
		for _, c := range built.Contracts.Contracts {
			if c.Role == contracts.RoleProvider && c.ID == contracts.ID(methodOf(target), pathOf(target)) {
				addFile(c.Repo, c.File)
				out.Repository = c.Repo
			}
		}
	} else {
		repo, rel := splitMemberTarget(m, target)
		if repo == "" {
			return out, nil
		}
		out.Repository = repo
		rc, _ := m.member(repo)
		if st, err := os.Stat(filepath.Join(rc.Path, filepath.FromSlash(rel))); err == nil && st.IsDir() {
			dirTarget[repo] = strings.TrimSuffix(filepath.ToSlash(rel), "/") + "/"
		} else {
			addFile(repo, rel)
		}
		if backend, err := open(rc.Path); err == nil {
			q, qerr := backend.Query(ctx, intelligence.QueryRequest{Operation: intelligence.OperationQuery, Mode: "get_blast_radius", Targets: []string{rel}, Limits: req.Limits, MinConfidence: req.MinConfidence})
			if qerr == nil {
				var br intelligence.BlastResult
				if json.Unmarshal(q.Data, &br) == nil {
					out.Local = &br
					for _, h := range br.Dependents {
						addFile(repo, h.File)
					}
				}
			}
		} else {
			out.Failures = append(out.Failures, Failure{Repository: repo, Operation: intelligence.OperationQuery, Error: err.Error()})
		}
	}
	for _, c := range built.Contracts.Contracts {
		if c.Role == contracts.RoleProvider && (affected[c.Repo][c.File] || dirTarget[c.Repo] != "" && strings.HasPrefix(c.File, dirTarget[c.Repo])) {
			out.Providers = append(out.Providers, c)
		}
	}
	out.Resolved = len(out.Providers) > 0 || out.Local != nil && out.Local.Resolved
	isAffected := map[string]bool{}
	for _, p := range out.Providers {
		isAffected[p.Repo+"\x00"+p.File+"\x00"+p.ID] = true
	}
	for _, l := range built.Contracts.Links {
		if !isAffected[l.Provider.Repo+"\x00"+l.Provider.File+"\x00"+l.Provider.ID] || l.Consumer.Repo == l.Provider.Repo {
			continue
		}
		out.Consumers = append(out.Consumers, CrossConsumer{Repository: l.Consumer.Repo, File: l.Consumer.File, Line: l.Consumer.Line, Contract: l.Provider.ID, Match: l.Match, Provider: l.Provider})
	}
	return out, nil
}

// items projects a cross-repository blast radius into query items.
func (b CrossBlast) items() []intelligence.QueryItem {
	var items []intelligence.QueryItem
	if b.Local != nil {
		for _, h := range b.Local.Dependents {
			items = append(items, intelligence.QueryItem{ID: "reach:" + b.Repository + ":" + h.ID, Title: h.ID, Summary: fmt.Sprintf("dependent at %d hop(s)", h.Hops), Path: h.File, Symbol: h.Name, Repository: b.Repository, Score: 1 / float64(h.Hops), Authority: intelligence.AuthorityInferred, Freshness: intelligence.FreshnessFresh})
		}
	}
	for _, c := range b.Consumers {
		items = append(items, intelligence.QueryItem{ID: fmt.Sprintf("consumer:%s:%s:%d:%s", c.Repository, c.File, c.Line, c.Contract), Title: c.Repository + ":" + c.File, Summary: fmt.Sprintf("calls %s (%s link to %s:%s:%d)", c.Contract, c.Match, c.Provider.Repo, c.Provider.File, c.Provider.Line), Path: c.File, Repository: c.Repository, Score: 1, Authority: intelligence.AuthorityInferred, Freshness: intelligence.FreshnessFresh,
			Evidence: []intelligence.Evidence{
				{Kind: intelligence.EvidenceStructural, Authority: intelligence.AuthorityInferred, Freshness: intelligence.FreshnessFresh, Repository: c.Repository, Path: c.File, StartLine: c.Line, EndLine: c.Line},
				{Kind: intelligence.EvidenceStructural, Authority: intelligence.AuthorityInferred, Freshness: intelligence.FreshnessFresh, Repository: c.Provider.Repo, Path: c.Provider.File, StartLine: c.Provider.Line, EndLine: c.Provider.Line},
			}})
	}
	return items
}

// splitMemberTarget resolves `member:path`, an absolute path inside a member,
// or a relative path that exists in exactly the first member (by name) that
// has it.
func splitMemberTarget(m Manifest, target string) (repo, rel string) {
	if i := strings.IndexByte(target, ':'); i > 0 {
		if _, ok := m.member(target[:i]); ok {
			return target[:i], strings.TrimPrefix(target[i+1:], "/")
		}
	}
	repos := append([]RepositoryConfig(nil), m.Repositories...)
	sort.Slice(repos, func(i, j int) bool { return repos[i].Identity.Name < repos[j].Identity.Name })
	for _, r := range repos {
		if filepath.IsAbs(target) {
			if rr, err := filepath.Rel(r.Path, resolveExistingPrefix(target)); err == nil && !strings.HasPrefix(rr, "..") {
				return r.Identity.Name, filepath.ToSlash(rr)
			}
			continue
		}
		if _, err := os.Stat(filepath.Join(r.Path, filepath.FromSlash(target))); err == nil {
			return r.Identity.Name, filepath.ToSlash(target)
		}
	}
	return "", ""
}

func methodOf(id string) string {
	parts := strings.SplitN(id, "::", 3)
	if len(parts) == 3 {
		return parts[1]
	}
	return ""
}

func pathOf(id string) string {
	parts := strings.SplitN(id, "::", 3)
	if len(parts) == 3 {
		return parts[2]
	}
	return ""
}
