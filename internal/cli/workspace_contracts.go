package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/canon/model"
	"github.com/chasedputnam/pyra/internal/contracts"
	"github.com/chasedputnam/pyra/internal/gitexec"
	"github.com/chasedputnam/pyra/internal/sarif"
	"github.com/chasedputnam/pyra/internal/workspace"
)

// This file holds the workspace contract commands (OKF-9S2QKMXCJ897):
// `workspace check` (CI conformance), `workspace breaking` (OpenAPI
// breaking-change guard), `workspace scan`, and `workspace diagnostics`.
// None of them feeds `pyra gate` (OKF-1S8PK4X03JRA REQ-103, REQ-109).

// SARIF rule IDs for workspace check.
const (
	ruleForbiddenEdge     = "workspace-forbidden-edge"
	ruleCycle             = "workspace-cycle"
	ruleMemberUnavailable = "workspace-member-unavailable"
)

// workspaceCheckReport is the `workspace check` result.
type workspaceCheckReport struct {
	Status     string              `json:"status"` // pass|fail
	Violations []workspace.Edge    `json:"violations"`
	Cycles     [][]string          `json:"cycles"`
	Failures   []workspace.Failure `json:"failures,omitempty"`
	Warning    string              `json:"warning,omitempty"`
}

// workspaceCheck evaluates the dependency rules and cycle detection over the
// extracted edges. code is 1 on a forbidden edge or cycle (or, with strict, an
// unavailable member) and 0 otherwise (REQ-402, REQ-403).
func workspaceCheck(ctx context.Context, root string, rebuild, strict bool) (workspaceCheckReport, workspace.Manifest, int, error) {
	m, err := workspace.Load(workspace.ManifestPath(root))
	if err != nil {
		return workspaceCheckReport{}, m, 2, fmt.Errorf("load workspace manifest: %w", err)
	}
	built, warning, err := workspace.EnsureEdges(ctx, m, rebuild)
	if err != nil {
		return workspaceCheckReport{}, m, 2, err
	}
	a := m.Analyze(built.Edges.Edges)
	rep := workspaceCheckReport{Status: "pass", Violations: a.Violations, Cycles: a.Cycles, Failures: built.Edges.Failures, Warning: warning}
	if rep.Violations == nil {
		rep.Violations = []workspace.Edge{}
	}
	if rep.Cycles == nil {
		rep.Cycles = [][]string{}
	}
	code := 0
	if len(a.Violations) > 0 || len(a.Cycles) > 0 || strict && len(built.Edges.Failures) > 0 {
		rep.Status, code = "fail", 1
	}
	return rep, m, code, nil
}

// memberRelative turns a member-relative path into a workspace-relative one.
func memberRelative(m workspace.Manifest, repo, file string) string {
	for _, r := range m.Repositories {
		if r.Identity.Name == repo {
			if rel, err := filepath.Rel(m.Root, filepath.Join(r.Path, filepath.FromSlash(file))); err == nil {
				return filepath.ToSlash(rel)
			}
		}
	}
	return file
}

// checkIssues renders the report as issues for SARIF (REQ-404).
func checkIssues(m workspace.Manifest, rep workspaceCheckReport) []model.Issue {
	var out []model.Issue
	for _, v := range rep.Violations {
		iss := model.Issue{Severity: "error", Code: ruleForbiddenEdge, Message: fmt.Sprintf("forbidden %s dependency %s → %s (%s)", v.Kind, v.FromRepository, v.ToRepository, v.Match)}
		if len(v.Evidence) > 0 {
			iss.Path, iss.Line = memberRelative(m, v.Evidence[0].Repository, v.Evidence[0].File), v.Evidence[0].Line
			iss.Message += ": " + v.Evidence[0].Detail
		}
		out = append(out, iss)
	}
	for _, c := range rep.Cycles {
		out = append(out, model.Issue{Severity: "error", Code: ruleCycle, Message: "cross-repository cycle: " + strings.Join(c, " → ")})
	}
	for _, f := range rep.Failures {
		out = append(out, model.Issue{Severity: "warning", Code: ruleMemberUnavailable, Message: fmt.Sprintf("member %s: %s", f.Repository, f.Error)})
	}
	return out
}

func workspaceCheckRun(cmd *cobra.Command, _ []string) error {
	root := repoRoot(cmd)
	rebuild, _ := cmd.Flags().GetBool("rebuild")
	strict, _ := cmd.Flags().GetBool("strict")
	sarifOut, _ := cmd.Flags().GetBool("sarif")
	rep, m, code, err := workspaceCheck(cmd.Context(), root, rebuild, strict)
	if err != nil {
		return err
	}
	// Cycle issues cite the first evidence line of the cycle's first edge.
	issues := checkIssues(m, rep)
	if built, lerr := workspace.LoadEdges(m.Root); lerr == nil {
		byPair := map[string]workspace.Edge{}
		for _, e := range built.Edges.Edges {
			if _, ok := byPair[e.FromRepository+"\x00"+e.ToRepository]; !ok {
				byPair[e.FromRepository+"\x00"+e.ToRepository] = e
			}
		}
		i := 0
		for k := range issues {
			if issues[k].Code != ruleCycle || i >= len(rep.Cycles) {
				continue
			}
			c := rep.Cycles[i]
			i++
			if len(c) > 1 {
				if e, ok := byPair[c[0]+"\x00"+c[1]]; ok && len(e.Evidence) > 0 {
					issues[k].Path, issues[k].Line = memberRelative(m, e.Evidence[0].Repository, e.Evidence[0].File), e.Evidence[0].Line
				}
			}
		}
	}
	switch {
	case sarifOut:
		b, _ := json.MarshalIndent(sarif.FromIssues("pyra-workspace-check", version, issues), "", "  ")
		fmt.Println(string(b))
	case jsonFlag(cmd):
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
	default:
		if rep.Warning != "" {
			fmt.Println("warning: " + rep.Warning)
		}
		fmt.Printf("pyra workspace check — %s: %d forbidden edge(s), %d cycle(s), %d unavailable member(s)\n", rep.Status, len(rep.Violations), len(rep.Cycles), len(rep.Failures))
		for _, iss := range issues {
			loc := ""
			if iss.Path != "" {
				loc = fmt.Sprintf(" (%s:%d)", iss.Path, iss.Line)
			}
			fmt.Printf("  %s: %s%s\n", iss.Code, iss.Message, loc)
		}
	}
	if code != 0 {
		os.Exit(code)
	}
	return nil
}

// breakingReport is the `workspace breaking` result.
type breakingReport struct {
	Repo  string         `json:"repo"`
	Base  string         `json:"base"`
	Head  string         `json:"head"` // "" = working tree
	Specs []breakingSpec `json:"specs"`
}

type breakingSpec struct {
	File       string               `json:"file"`
	Comparison contracts.Comparison `json:"comparison"`
}

// validRevision rejects values git could read as an option or a range.
func validRevision(rev string) error {
	switch {
	case rev == "":
		return fmt.Errorf("revision is required")
	case strings.HasPrefix(rev, "-"), strings.Contains(rev, ".."), strings.ContainsAny(rev, " \t\n\r"), len(rev) > 256:
		return fmt.Errorf("invalid revision %q", rev)
	}
	return nil
}

// gitShow reads path at rev in dir; nil when absent.
func gitShow(dir, rev, path string) []byte {
	out, err := gitexec.Runner{Dir: dir}.Output("show", rev+":"+path)
	if err != nil {
		return nil
	}
	return out
}

func isSpecName(p string) bool {
	b := strings.ToLower(filepath.Base(p))
	ext := filepath.Ext(b)
	return (strings.HasPrefix(b, "openapi") || strings.HasPrefix(b, "swagger")) && (ext == ".json" || ext == ".yaml" || ext == ".yml")
}

// workspaceBreaking compares a member's OpenAPI documents between two
// revisions and attaches the consumers linked to each affected operation
// (REQ-601–REQ-606).
func workspaceBreaking(ctx context.Context, root, repo, base, head, spec string) (breakingReport, error) {
	rep := breakingReport{Repo: repo, Base: base, Head: head, Specs: []breakingSpec{}}
	m, err := workspace.Load(workspace.ManifestPath(root))
	if err != nil {
		return rep, fmt.Errorf("load workspace manifest: %w", err)
	}
	var member workspace.RepositoryConfig
	found := false
	for _, r := range m.Repositories {
		if r.Identity.Name == repo {
			member, found = r, true
		}
	}
	if !found {
		return rep, fmt.Errorf("repo %q is not a workspace member", repo)
	}
	if err := validRevision(base); err != nil {
		return rep, err
	}
	if head != "" {
		if err := validRevision(head); err != nil {
			return rep, err
		}
	}
	built, _, err := workspace.EnsureEdges(ctx, m, false)
	if err != nil {
		return rep, err
	}
	var specs []string
	if spec != "" {
		specs = []string{filepath.ToSlash(filepath.Clean(spec))}
	} else {
		set := map[string]bool{}
		for _, c := range built.Contracts.Contracts {
			if c.Repo == repo && c.Framework == "openapi" {
				set[c.File] = true
			}
		}
		if out, err := (gitexec.Runner{Dir: member.Path}).Output("ls-tree", "-r", "--name-only", base); err == nil {
			for _, p := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				if isSpecName(p) {
					set[p] = true
				}
			}
		}
		for p := range set {
			specs = append(specs, p)
		}
		sort.Strings(specs)
	}
	var consumers []contracts.Contract
	for _, c := range built.Contracts.Contracts {
		if c.Role == contracts.RoleConsumer {
			consumers = append(consumers, c)
		}
	}
	for _, p := range specs {
		if strings.HasPrefix(p, "../") || filepath.IsAbs(p) {
			return rep, fmt.Errorf("spec %s escapes the member", p)
		}
		baseDoc := gitShow(member.Path, base, p)
		var headDoc []byte
		if head == "" {
			headDoc, _ = os.ReadFile(filepath.Join(member.Path, filepath.FromSlash(p)))
		} else {
			headDoc = gitShow(member.Path, head, p)
		}
		cmp := contracts.CompareOpenAPI(baseDoc, headDoc)
		for i := range cmp.Findings {
			f := &cmp.Findings[i]
			provider := contracts.NewProvider(repo, p, f.Line, "openapi", f.Method, f.Path)
			f.Consumers = contracts.LinkAll([]contracts.Contract{provider}, consumers, m.ServiceBases)
		}
		rep.Specs = append(rep.Specs, breakingSpec{File: p, Comparison: cmp})
	}
	return rep, nil
}

func workspaceBreakingRun(cmd *cobra.Command, _ []string) error {
	repo, _ := cmd.Flags().GetString("repo")
	base, _ := cmd.Flags().GetString("base")
	head, _ := cmd.Flags().GetString("head")
	spec, _ := cmd.Flags().GetString("spec")
	strict, _ := cmd.Flags().GetBool("strict")
	rep, err := workspaceBreaking(cmd.Context(), repoRoot(cmd), repo, base, head, spec)
	if err != nil {
		return err
	}
	findings, uncertain := 0, 0
	for _, s := range rep.Specs {
		findings += len(s.Comparison.Findings)
		if s.Comparison.Status == contracts.ComparisonUncertain {
			uncertain++
		}
	}
	if jsonFlag(cmd) {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
	} else {
		headLabel := head
		if headLabel == "" {
			headLabel = "working tree"
		}
		fmt.Printf("pyra workspace breaking — %s %s..%s: %d breaking change(s), %d uncertain comparison(s)\n", repo, base, headLabel, findings, uncertain)
		if len(rep.Specs) == 0 {
			fmt.Println("  no OpenAPI document found")
		}
		for _, s := range rep.Specs {
			fmt.Printf("  %s: %s", s.File, s.Comparison.Status)
			if s.Comparison.Reason != "" {
				fmt.Printf(" (%s)", s.Comparison.Reason)
			}
			fmt.Println()
			for _, f := range s.Comparison.Findings {
				prop := ""
				if f.Property != "" {
					prop = " " + f.Property
				}
				fmt.Printf("    %s %s %s%s %s\n", f.Kind, f.Method, f.Path, prop, f.Detail)
				for _, l := range f.Consumers {
					fmt.Printf("      consumer %s:%s:%d (%s)\n", l.Consumer.Repo, l.Consumer.File, l.Consumer.Line, l.Match)
				}
			}
		}
	}
	if findings > 0 || strict && uncertain > 0 {
		os.Exit(1)
	}
	return nil
}

// workspaceScanRun rebuilds the contract and edge data and summarizes it.
func workspaceScanRun(cmd *cobra.Command, _ []string) error {
	m, _, err := loadWorkspace(cmd)
	if err != nil {
		return err
	}
	built, _, err := workspace.EnsureEdges(cmd.Context(), m, true)
	if err != nil {
		return err
	}
	summary := scanSummary(built)
	if jsonFlag(cmd) {
		b, _ := json.MarshalIndent(summary, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fmt.Printf("pyra workspace scan — %d provider(s), %d consumer(s), %d exact and %d candidate link(s), %d edge(s), %d unavailable member(s)\n",
		summary.Providers, summary.Consumers, summary.Exact, summary.Candidate, summary.Edges, len(built.Edges.Failures))
	for _, r := range sortedReasonKeys(summary.Unmatched) {
		fmt.Printf("  unmatched %s: %d\n", r, summary.Unmatched[r])
	}
	fmt.Printf("  written to %s\n", workspace.DataDir(m.Root))
	return nil
}

type workspaceScanSummary struct {
	Providers int                 `json:"providers"`
	Consumers int                 `json:"consumers"`
	Exact     int                 `json:"exact_links"`
	Candidate int                 `json:"candidate_links"`
	Unmatched map[string]int      `json:"unmatched"`
	Edges     int                 `json:"edges"`
	Failures  []workspace.Failure `json:"failures,omitempty"`
}

func scanSummary(b workspace.BuildResult) workspaceScanSummary {
	s := workspaceScanSummary{Unmatched: map[string]int{}, Edges: len(b.Edges.Edges), Failures: b.Edges.Failures}
	for _, c := range b.Contracts.Contracts {
		switch {
		case c.Role == contracts.RoleProvider:
			s.Providers++
		case c.Unmatched != "":
			s.Consumers++
			s.Unmatched[c.Unmatched]++
		default:
			s.Consumers++
		}
	}
	for _, l := range b.Contracts.Links {
		if l.Match == contracts.MatchExact {
			s.Exact++
		} else {
			s.Candidate++
		}
	}
	return s
}

func sortedReasonKeys(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// workspaceDiagnosticsRun lists unavailable members, extractor diagnostics,
// and unmatched consumers with their reasons.
func workspaceDiagnosticsRun(cmd *cobra.Command, _ []string) error {
	m, _, err := loadWorkspace(cmd)
	if err != nil {
		return err
	}
	built, warning, err := workspace.EnsureEdges(cmd.Context(), m, false)
	if err != nil {
		return err
	}
	var unmatched []contracts.Contract
	for _, c := range built.Contracts.Contracts {
		if c.Unmatched != "" {
			unmatched = append(unmatched, c)
		}
	}
	out := map[string]any{"failures": built.Edges.Failures, "diagnostics": built.Contracts.Diagnostics, "unmatched": unmatched, "warning": warning}
	if jsonFlag(cmd) {
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fmt.Printf("pyra workspace diagnostics — %d unavailable member(s), %d diagnostic(s), %d unmatched consumer(s)\n", len(built.Edges.Failures), len(built.Contracts.Diagnostics), len(unmatched))
	for _, f := range built.Edges.Failures {
		fmt.Printf("  unavailable %s: %s\n", f.Repository, f.Error)
	}
	for _, d := range built.Contracts.Diagnostics {
		fmt.Printf("  diagnostic %s\n", d)
	}
	for _, c := range unmatched {
		fmt.Printf("  unmatched %s %s:%s:%d %s\n", c.Unmatched, c.Repo, c.File, c.Line, c.Detail)
	}
	return nil
}

// workspaceContractCommands builds the contract subcommands of `pyra workspace`.
func workspaceContractCommands() []*cobra.Command {
	check := intelCommand("check", "Check workspace dependency rules and cross-repository cycles (exit 1 on a violation)", workspaceCheckRun)
	check.Flags().Bool("sarif", false, "Output SARIF")
	check.Flags().Bool("rebuild", false, "Re-extract contracts and edges before checking")
	check.Flags().Bool("strict", false, "Also fail when a member is unavailable")
	breaking := intelCommand("breaking", "Report breaking OpenAPI changes of a member between revisions (exit 1 on a breaking change)", workspaceBreakingRun)
	breaking.Flags().String("repo", "", "Workspace member whose OpenAPI documents to compare")
	breaking.Flags().String("base", "", "Base revision")
	breaking.Flags().String("head", "", "Head revision (default: the working tree)")
	breaking.Flags().String("spec", "", "Member-relative OpenAPI document (default: every OpenAPI document)")
	breaking.Flags().Bool("strict", false, "Also fail when a comparison is uncertain")
	_ = breaking.MarkFlagRequired("repo")
	_ = breaking.MarkFlagRequired("base")
	scan := intelCommand("scan", "Re-extract workspace contracts and edges and summarize them", workspaceScanRun)
	diag := intelCommand("diagnostics", "List unavailable members, extraction diagnostics, and unmatched consumers", workspaceDiagnosticsRun)
	return []*cobra.Command{check, breaking, scan, diag}
}
