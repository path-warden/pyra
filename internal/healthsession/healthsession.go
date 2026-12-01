// Package healthsession builds one code-health analysis — inputs, triage
// hook, and refactoring inputs — shared by `pyra health` and the MCP health
// tools, so both faces return the same findings and plans
// (OKF-GZQ0FA2VP32F REQ-205).
package healthsession

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chasedputnam/pyra/internal/codegraph"
	"github.com/chasedputnam/pyra/internal/codehealth"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/gitexec"
	"github.com/chasedputnam/pyra/internal/gitint"
	"github.com/chasedputnam/pyra/internal/refactor"
	"github.com/chasedputnam/pyra/internal/statepath"
	"github.com/chasedputnam/pyra/internal/store"
	"github.com/chasedputnam/pyra/internal/triage"
)

// Session is one analysis over a store root.
type Session struct {
	In     codehealth.Inputs
	Config config.Config
	Triage *triage.Store
	// Warning reports an unreadable triage file ignored for this run
	// (REQ-409).
	Warning string
	owned   *store.Store
}

// Options configures a session. Ops and Store are reused when given.
type Options struct {
	Ops      *codeintel.Ops
	Store    *store.Store
	Coverage string
}

// New builds the session for root.
func New(root string, opts Options) (*Session, error) {
	cfg, err := config.Load(root)
	if err != nil {
		return nil, err
	}
	ops := opts.Ops
	if ops == nil {
		ops = codeintel.NewOps(nil, root)
	}
	var roots []string
	for _, r := range cfg.CodeRoots {
		roots = append(roots, filepath.Join(root, r))
	}
	s := &Session{Config: cfg, In: codehealth.Inputs{Ops: ops, Roots: roots, Root: root, Store: opts.Store}}
	if h, ok := gitint.New(root, gitint.DefaultWindow); ok {
		s.In.History = h
	}
	if g, err := codegraph.Build(ops, roots, codegraph.Options{}); err == nil {
		s.In.Graph = g
	}
	if s.In.Store == nil {
		if st, err := store.Load(root, cfg); err == nil {
			s.In.Store, s.owned = st, st
		}
	}
	if opts.Coverage != "" {
		if cov, err := codehealth.ParseCoverage(opts.Coverage); err == nil {
			s.In.Coverage = cov
		}
	}
	s.Triage = triage.Open(root, cfg)
	s.Reload()
	return s, nil
}

// Reload re-reads the triage file into the hook.
func (s *Session) Reload() {
	entries, err := s.Triage.Load()
	s.Warning = ""
	if err != nil {
		s.Warning, entries = err.Error()+"; triage is ignored for this run", nil
	}
	s.In.Triage = triage.Hook(s.In.Root, entries)
}

// Analyze runs code health.
func (s *Session) Analyze() (codehealth.Report, error) {
	rep, err := codehealth.Analyze(s.In)
	rep.TriageWarning = s.Warning
	return rep, err
}

// RefactorInputs are the plan-generation inputs.
func (s *Session) RefactorInputs() refactor.Inputs {
	return refactor.Inputs{Root: s.In.Root, Ops: s.In.Ops, Graph: s.In.Graph, History: s.In.History}
}

// Plans analyzes and returns the ranked refactoring plans.
func (s *Session) Plans() ([]refactor.Plan, codehealth.Report, error) {
	rep, err := s.Analyze()
	if err != nil {
		return nil, rep, err
	}
	return refactor.Plans(rep, s.RefactorInputs()), rep, nil
}

// Close releases a store the session opened.
func (s *Session) Close() {
	if s.owned != nil {
		_ = s.owned.Close()
	}
}

// Listing is the plans payload of `pyra health --refactoring-targets` and
// get_health{include:["plans"]}.
type Listing struct {
	Plans []refactor.Plan `json:"plans"`
	Total int             `json:"total"`
}

// Limit returns the first limit plans (0 = all).
func Limit(plans []refactor.Plan, limit int) Listing {
	out := Listing{Plans: plans, Total: len(plans)}
	if limit > 0 && len(plans) > limit {
		out.Plans = plans[:limit]
	}
	if out.Plans == nil {
		out.Plans = []refactor.Plan{}
	}
	return out
}

// StateKey identifies the repository state a session was built from: HEAD,
// the working-tree status (excluding .pyra), and the triage file's size and
// modification time. A long-running server rebuilds its session when the key
// changes, so plans, patches, and triage never use stale graph edges
// (OKF-GZQ0FA2VP32F REQ-205, REQ-304). Git runs read-only (no optional
// locks) and is bounded by a short timeout.
func StateKey(root string) string {
	h := sha256.New()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var outs [][]byte
	status := append([]string{"status", "--porcelain", "-z", "--untracked-files=all", "--", "."}, statepath.Excludes(root)...)
	for _, args := range [][]string{{"rev-parse", "HEAD", "--show-toplevel"}, status} {
		out, err := gitexec.Runner{Dir: root}.OutputContext(ctx, args...)
		if err != nil {
			// Outside git every call is a fresh state.
			return fmt.Sprintf("nogit-%d", time.Now().UnixNano())
		}
		h.Write(out)
		h.Write([]byte{0})
		outs = append(outs, out)
	}
	// The status lists which files changed, not their contents: hash each
	// changed file's size and modification time too, so further edits to an
	// already-modified file also change the key.
	lines := strings.Split(strings.TrimSpace(string(outs[0])), "\n")
	top := lines[len(lines)-1]
	fields := strings.Split(string(outs[1]), "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		if fi, err := os.Stat(filepath.Join(top, f[3:])); err == nil {
			_, _ = fmt.Fprintf(h, "%s:%d:%d\x00", f[3:], fi.Size(), fi.ModTime().UnixNano())
		}
		if f[0] == 'R' || f[0] == 'C' || f[1] == 'R' || f[1] == 'C' {
			i++
		}
	}
	if fi, err := os.Stat(statepath.Intelligence(root, "triage.json")); err == nil {
		_, _ = fmt.Fprintf(h, "%d:%d", fi.Size(), fi.ModTime().UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil))
}
