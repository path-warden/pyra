package hookctx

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
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/chasedputnam/pyra/internal/changegate"
	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/gitexec"
	"github.com/chasedputnam/pyra/internal/statepath"
	"github.com/chasedputnam/pyra/internal/store"
)

// DefaultBriefingMaxChars is the session-start briefing limit (REQ-105).
const DefaultBriefingMaxChars = 1500

// Config configures the context hooks. Only BriefingMaxChars comes from
// .okf/config.yaml (hooks.briefing_max_chars); the function fields are seams
// for tests and default to the real implementations.
type Config struct {
	BriefingMaxChars int

	// Now returns the current time (session-state timestamps and pruning).
	Now func() time.Time
	// LoadStore loads the store read-only (default: store.LoadCanon, which
	// skips the Reference tier and search index to stay within the deadline).
	LoadStore func(root string, cfg config.Config) (*store.Store, error)
	// ChangedFiles lists working-tree changes relative to HEAD, store-relative.
	ChangedFiles func(ctx context.Context, root string) ([]string, error)
	// LiveRevision returns HEAD plus a dirty-tree suffix, as the intelligence
	// status does; "" when the root is not a git repository.
	LiveRevision func(ctx context.Context, root string) string
	// SessionKey is used when the payload carries no session ID.
	SessionKey func(cwd string) string
}

type fileConfig struct {
	Hooks struct {
		BriefingMaxChars int `yaml:"briefing_max_chars"`
	} `yaml:"hooks"`
}

// LoadConfig reads hooks.briefing_max_chars from <root>/.okf/config.yaml,
// falling back to the default for a missing, unreadable, or non-positive value.
func LoadConfig(root string) Config {
	cfg := Config{BriefingMaxChars: DefaultBriefingMaxChars}
	data, err := os.ReadFile(config.Path(root))
	if err != nil {
		return cfg
	}
	var fc fileConfig
	if yaml.Unmarshal(data, &fc) == nil && fc.Hooks.BriefingMaxChars > 0 {
		cfg.BriefingMaxChars = fc.Hooks.BriefingMaxChars
	}
	return cfg
}

func (c Config) withDefaults() Config {
	if c.BriefingMaxChars <= 0 {
		c.BriefingMaxChars = DefaultBriefingMaxChars
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.LoadStore == nil {
		c.LoadStore = store.LoadCanon
	}
	if c.ChangedFiles == nil {
		c.ChangedFiles = changedFiles
	}
	if c.LiveRevision == nil {
		c.LiveRevision = liveRevision
	}
	if c.SessionKey == nil {
		c.SessionKey = func(cwd string) string { return fmt.Sprintf("%s|%d", cwd, os.Getppid()) }
	}
	return c
}

// FindRoot walks up from dir to the nearest directory holding .okf/config.yaml.
func FindRoot(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for cur := abs; ; {
		if fi, err := os.Stat(config.Path(cur)); err == nil && !fi.IsDir() {
			return cur, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", errors.New("not inside a pyra store")
		}
		cur = parent
	}
}

// Run computes a hook's output for root. It writes nothing except the pre-edit
// session de-duplication state (REQ-305), and only while ctx is live.
func Run(ctx context.Context, root string, host Host, event Event, p Payload, cfg Config) (Output, error) {
	cfg = cfg.withDefaults()
	storeCfg, err := config.Load(root)
	if err != nil {
		return Output{}, err
	}
	st, err := cfg.LoadStore(root, storeCfg)
	if err != nil {
		return Output{}, err
	}
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	switch event {
	case EventSessionStart:
		return sessionStart(ctx, root, st, cfg)
	case EventPreEdit:
		return preEdit(ctx, root, st, p, cfg)
	}
	return Output{}, fmt.Errorf("unknown event %q", event)
}

// governed groups findings by artifact, listing each artifact's files.
type governed struct {
	ID, Title string
	Files     []string
}

func groupByArtifact(fs []changegate.Finding) []governed {
	idx := map[string]int{}
	var out []governed
	for _, f := range fs {
		i, ok := idx[f.Artifact]
		if !ok {
			i = len(out)
			idx[f.Artifact] = i
			out = append(out, governed{ID: f.Artifact, Title: f.Title})
		}
		out[i].Files = append(out[i].Files, f.File)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func sessionStart(ctx context.Context, root string, st *store.Store, cfg Config) (Output, error) {
	lines := []string{
		"Pyra index: " + indexFreshness(root, cfg.LiveRevision(ctx, root)),
		fmt.Sprintf("Accepted Canon: %d", acceptedCount(st)),
	}
	changed, err := cfg.ChangedFiles(ctx, root)
	if err != nil && !errors.Is(err, changegate.ErrNoChangeSource) {
		return Output{}, err
	}
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	var entries []string
	for _, g := range groupByArtifact(changegate.Governing(st, changed)) {
		entries = append(entries, fmt.Sprintf("- %s %s (%s)", g.ID, g.Title, strings.Join(g.Files, ", ")))
	}
	return Output{Text: fitBriefing(lines, entries, cfg.BriefingMaxChars)}, nil
}

// fitBriefing trims whole list entries from the end until the text fits limit
// (REQ-105), noting how many were omitted.
func fitBriefing(head, entries []string, limit int) string {
	const title = "Governing Canon for changed files:"
	for keep := len(entries); keep >= 0; keep-- {
		lines := append([]string(nil), head...)
		if keep > 0 || len(entries) > 0 {
			lines = append(lines, title)
			lines = append(lines, entries[:keep]...)
			if omitted := len(entries) - keep; omitted > 0 {
				lines = append(lines, fmt.Sprintf("- (%d more omitted; run `pyra gate --since HEAD` for the full list)", omitted))
			}
		}
		if text := strings.Join(lines, "\n"); utf8.RuneCountInString(text) <= limit {
			return text
		}
	}
	return trimLines(strings.Join(head, "\n"), limit)
}

func acceptedCount(st *store.Store) int {
	n := 0
	for i := range st.Canon {
		if changegate.IsGoverningStatus(st.Canon[i].Status) {
			n++
		}
	}
	return n
}

// indexFreshness compares the published snapshot revision with the live
// revision, using the intelligence status definition of fresh (REQ-102).
func indexFreshness(root, live string) string {
	data, err := os.ReadFile(statepath.Intelligence(root, "manifest.json"))
	if err != nil {
		return "absent"
	}
	var m struct {
		Revision string `json:"revision"`
	}
	if json.Unmarshal(data, &m) != nil || m.Revision == "" {
		return "absent"
	}
	if live == "" {
		return fmt.Sprintf("indexed %s (HEAD unavailable)", shortRev(m.Revision))
	}
	if live == m.Revision {
		return "fresh"
	}
	return fmt.Sprintf("stale (indexed %s, HEAD %s)", shortRev(m.Revision), shortRev(live))
}

// shortRev abbreviates "<sha>[-dirty-<hash>]" to "<sha7>[-dirty]".
func shortRev(rev string) string {
	sha, dirty, _ := strings.Cut(rev, "-dirty")
	if len(sha) > 7 {
		sha = sha[:7]
	}
	if dirty != "" || strings.Contains(rev, "-dirty") {
		return sha + "-dirty"
	}
	return sha
}

// gitRead runs a read-only git command bounded by Deadline. Optional locks
// are disabled so `git status` never refreshes and rewrites .git/index
// (REQ-305) or contends with the agent's own git for index.lock.
func gitRead(ctx context.Context, root string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, Deadline)
	defer cancel()
	return gitexec.Runner{Dir: root}.OutputContext(ctx, args...)
}

// changedFiles lists files changed relative to HEAD (staged or not),
// including untracked files, store-relative. It reads `git status` rather
// than `git diff HEAD`, because diff refreshes and rewrites .git/index even
// with optional locks disabled. Outside git it reports ErrNoChangeSource.
func changedFiles(ctx context.Context, root string) ([]string, error) {
	top, err := gitRead(ctx, root, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, changegate.ErrNoChangeSource
	}
	out, err := gitRead(ctx, root, append([]string{"status", "--porcelain", "-z", "--untracked-files=all", "--", "."}, statepath.Excludes(root)...)...)
	if err != nil {
		return nil, err
	}
	base := strings.TrimSpace(string(top))
	var abs []string
	fields := strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		abs = append(abs, filepath.Join(base, f[3:]))
		if f[0] == 'R' || f[0] == 'C' || f[1] == 'R' || f[1] == 'C' {
			i++ // the rename/copy source follows; the destination is the changed file
		}
	}
	return changegate.ChangedFiles(root, changegate.Source{Kind: changegate.SourceExplicit, Files: abs})
}

// liveRevision mirrors the intelligence status revision: HEAD, plus a hash of
// `git status --porcelain` (excluding .pyra) when the tree is dirty.
func liveRevision(ctx context.Context, root string) string {
	out, err := gitRead(ctx, root, "rev-parse", "HEAD")
	if err != nil {
		return ""
	}
	rev := strings.TrimSpace(string(out))
	sb, err := gitRead(ctx, root, append([]string{"status", "--porcelain", "--", "."}, statepath.Excludes(root)...)...)
	if err == nil && len(sb) > 0 {
		h := sha256.Sum256(sb)
		rev += "-dirty-" + hex.EncodeToString(h[:])
	}
	return rev
}

func preEdit(ctx context.Context, root string, st *store.Store, p Payload, cfg Config) (Output, error) {
	base := p.Cwd
	if base == "" {
		base = root
	}
	var targets []string
	for _, tp := range p.TargetPaths {
		if rel, ok := storeRelative(root, base, tp); ok {
			targets = append(targets, rel)
		}
	}
	findings := changegate.Governing(st, targets)
	if len(findings) == 0 {
		return Output{}, nil // ungoverned: no output (REQ-203)
	}

	key := p.SessionID
	if key == "" {
		key = cfg.SessionKey(p.Cwd)
	}
	state := loadState(root, key)
	cited := map[string]bool{}
	for _, id := range state.Cited {
		cited[id] = true
	}

	// One notice line per target path, citing only artifacts new this session.
	byFile := map[string][]changegate.Finding{}
	var files []string
	for _, f := range findings {
		if cited[f.Artifact] {
			continue
		}
		if _, ok := byFile[f.File]; !ok {
			files = append(files, f.File)
		}
		byFile[f.File] = append(byFile[f.File], f)
	}
	// Lines are trimmed to the host limit here, before anything is recorded,
	// so an artifact cut by the limit is never recorded as cited.
	var lines, newly []string
	size := 0
	for _, file := range files {
		var parts, ids []string
		for _, f := range byFile[file] {
			if cited[f.Artifact] {
				continue // already cited for an earlier file in this call
			}
			cited[f.Artifact] = true
			ids = append(ids, f.Artifact)
			parts = append(parts, f.Artifact+" "+f.Title)
		}
		if len(parts) == 0 {
			continue
		}
		line := fmt.Sprintf("Canon governing %s: %s", file, strings.Join(parts, "; "))
		n := utf8.RuneCountInString(line)
		if len(lines) > 0 {
			n++ // newline
		}
		if size+n > hostContextLimit {
			break
		}
		size += n
		lines = append(lines, line)
		newly = append(newly, ids...)
	}
	if len(lines) == 0 {
		return Output{}, nil // nothing new to cite (REQ-202)
	}
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	now := cfg.Now()
	commit := func() error {
		// Merge with state another concurrent hook may have saved since it
		// was loaded, so parallel tool calls do not drop each other's
		// citations.
		merged := loadState(root, key)
		have := map[string]bool{}
		for _, id := range merged.Cited {
			have[id] = true
		}
		for _, id := range append(state.Cited, newly...) {
			if !have[id] {
				have[id] = true
				merged.Cited = append(merged.Cited, id)
			}
		}
		return saveState(root, key, merged, now)
	}
	return Output{Text: strings.Join(lines, "\n"), commit: commit}, nil
}

// storeRelative converts a host path (absolute, or relative to base) to a
// store-relative slash path, rejecting paths outside the store.
func storeRelative(root, base, p string) (string, bool) {
	abs := p
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(base, p)
	}
	rootAbs := realPath(root)
	absReal := realPath(abs)
	rel, err := filepath.Rel(rootAbs, absReal)
	if err != nil {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return rel, true
}

// realPath resolves symlinks on the longest existing prefix of p, so a file
// about to be created still maps into a symlinked store root (e.g. macOS
// /var → /private/var).
func realPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	var tail []string
	cur := abs
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{resolved}, tail...)
			return filepath.Join(parts...)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
	}
}
