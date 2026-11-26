// Package trusted resolves the configuration and Canon that judge a change
// from a source the change cannot edit: a file the caller supplies, or the git
// objects of a commit (OKF-GRGF6NN9NVWE Requirement 1).
//
// A pipeline that runs `pyra gate` on a change an agent wrote cannot trust the
// working tree, because the agent controls it, including any .okf/config.yaml
// and any Canon in it. With --config, the enforcement policy comes from the
// caller. With --canon-ref, Canon comes from a commit, read through git objects
// rather than a checkout: every blob under the Canon roots is written to a
// private temporary directory, and the gate loads Canon from there.
package trusted

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/chasedputnam/pyra/internal/canon/model"
	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/gitexec"
	"github.com/chasedputnam/pyra/internal/safepath"
	"github.com/chasedputnam/pyra/internal/statepath"
)

// CodeUnsafeEntry is the blocking finding for an entry under a Canon root at
// the trusted commit that Pyra will not load: a symbolic link, a submodule, or
// a path that is not a plain relative path (REQ-104).
const CodeUnsafeEntry = "canon-ref-unsafe-entry"

// MaxBlobBytes bounds one Canon file read from a commit. A larger blob ends the
// run instead of being read into memory.
const MaxBlobBytes = 16 << 20

// maxBlobBytes is MaxBlobBytes, as a variable a test can lower.
var maxBlobBytes int64 = MaxBlobBytes

// Source says where the trusted inputs come from. An empty field means the
// working tree, as before this package existed.
type Source struct {
	ConfigFile string // --config
	CanonRef   string // --canon-ref
}

// Resolved holds the inputs a gate run uses.
type Resolved struct {
	Config     config.Config
	ConfigFrom string // "file", "commit", "worktree", or "default"
	// ConfigBytes are the configuration bytes used, or nil for the default.
	ConfigBytes []byte
	// CanonRoot is the store root to load Canon from: the store itself, or a
	// temporary directory holding the Canon of the trusted commit.
	CanonRoot string
	CanonFrom string // "commit" or "worktree"
	CanonRef  string // the trusted commit's full ID, when CanonFrom is "commit"
	// Isolated is true when CanonRoot is a temporary directory. The store must
	// then be loaded with store.LoadIsolated.
	Isolated bool
	// Unsafe holds a CodeUnsafeEntry finding for each entry not loaded.
	Unsafe  []model.Issue
	cleanup func() error
}

// Cleanup removes the temporary directory, if any. It is safe to call more
// than once. A caller that ends the process with os.Exit must call it first,
// because os.Exit skips deferred calls.
func (r *Resolved) Cleanup() error {
	if r == nil || r.cleanup == nil {
		return nil
	}
	err := r.cleanup()
	r.cleanup = nil
	return err
}

// Resolve reads the trusted inputs for the store at storeRoot. Every error
// means Pyra could not evaluate the change as asked, and it never falls back to
// the working tree (REQ-105).
func Resolve(storeRoot string, src Source) (Resolved, error) {
	var r Resolved
	if src.ConfigFile != "" {
		data, err := os.ReadFile(src.ConfigFile)
		if err != nil {
			return Resolved{}, fmt.Errorf("--config: %w", err)
		}
		if r.Config, err = config.LoadBytes(data); err != nil {
			return Resolved{}, fmt.Errorf("--config %s: %w", src.ConfigFile, err)
		}
		r.ConfigFrom, r.ConfigBytes = "file", data
	}
	if src.CanonRef == "" {
		if src.ConfigFile == "" {
			cfg, err := config.Load(storeRoot)
			if err != nil {
				return Resolved{}, err
			}
			r.Config, r.ConfigFrom = cfg, "default"
			if data, err := os.ReadFile(config.Path(storeRoot)); err == nil {
				r.ConfigFrom, r.ConfigBytes = "worktree", data
			}
		}
		r.CanonRoot, r.CanonFrom = storeRoot, "worktree"
		return r, nil
	}
	if err := materialize(storeRoot, src, &r); err != nil {
		_ = r.Cleanup()
		return Resolved{}, err
	}
	return r, nil
}

// materialize reads the configuration (unless it came from a file) and every
// Canon file of src.CanonRef into a new temporary directory.
func materialize(storeRoot string, src Source, r *Resolved) error {
	if !gitexec.Available() {
		return errors.New("--canon-ref: git is not available")
	}
	if err := checkRef(src.CanonRef); err != nil {
		return err
	}
	git := gitexec.Runner{Dir: storeRoot}
	out, err := git.Output("rev-parse", "--verify", "--quiet", src.CanonRef+"^{commit}")
	if err != nil {
		return fmt.Errorf("--canon-ref %q does not name a commit in this repository", src.CanonRef)
	}
	ref := strings.TrimSpace(string(out))
	out, err = git.Output("rev-parse", "--show-prefix")
	if err != nil {
		return fmt.Errorf("--canon-ref: %w", err)
	}
	prefix := strings.TrimSpace(string(out)) // the store's path inside the repository, with a trailing slash
	r.CanonRef, r.CanonFrom, r.Isolated = ref, "commit", true

	if src.ConfigFile == "" {
		cfg, from, data, err := configAt(git, ref, prefix)
		if err != nil {
			return err
		}
		r.Config, r.ConfigFrom, r.ConfigBytes = cfg, from, data
	}

	tmp, err := statepath.MkdirTemp("", "pyra-canon-*")
	if err != nil {
		return err
	}
	r.CanonRoot = tmp
	r.cleanup = func() error { return statepath.RemoveAll(tmp) }

	var files []treeEntry
	for _, configured := range r.Config.CanonRoots {
		root := path.Clean(filepath.ToSlash(configured))
		if !plainRelative(root) {
			return fmt.Errorf("canon root %q is not a plain relative path inside the store", configured)
		}
		entries, err := listTree(git, ref, prefix+root)
		if err != nil {
			return err
		}
		for _, e := range entries {
			rel := strings.TrimPrefix(e.path, prefix)
			switch {
			case strings.HasPrefix(e.path, prefix) && rel != root && !strings.HasPrefix(rel, root+"/") && plainRelative(rel):
				// ls-tree matched a path outside this root; it is not Canon.
			case !strings.HasPrefix(e.path, prefix) || !plainRelative(rel):
				r.Unsafe = append(r.Unsafe, unsafeEntry(e.path, "path", "is not a plain relative path"))
			case e.mode == "120000":
				r.Unsafe = append(r.Unsafe, unsafeEntry(rel, "symlink", "is a symbolic link"))
			case e.mode == "160000":
				r.Unsafe = append(r.Unsafe, unsafeEntry(rel, "submodule", "is a submodule"))
			case e.kind == "blob" && (e.mode == "100644" || e.mode == "100755"):
				e.path = rel
				files = append(files, e)
			}
		}
	}
	return writeBlobs(git, tmp, files)
}

// configAt reads .okf/config.yaml for the store at the trusted commit, or the
// default configuration when the commit has none (REQ-103).
func configAt(git gitexec.Runner, ref, prefix string) (config.Config, string, []byte, error) {
	name := prefix + ".okf/config.yaml"
	entries, err := listTree(git, ref, name)
	if err != nil {
		return config.Config{}, "", nil, err
	}
	if len(entries) == 0 {
		return config.Default(), "default", nil, nil
	}
	e := entries[0]
	if e.kind != "blob" || (e.mode != "100644" && e.mode != "100755") {
		return config.Config{}, "", nil, fmt.Errorf("%s at %s is not a regular file (mode %s)", name, ref, e.mode)
	}
	data, err := git.Output("cat-file", "blob", e.object)
	if err != nil {
		return config.Config{}, "", nil, err
	}
	cfg, err := config.LoadBytes(data)
	if err != nil {
		return config.Config{}, "", nil, fmt.Errorf("%s at %s: %w", name, ref, err)
	}
	return cfg, "commit", data, nil
}

type treeEntry struct {
	mode, kind, object, path string
}

// listTree lists every entry at or under path in the trusted commit, recursing
// into trees. An absent path lists nothing.
func listTree(git gitexec.Runner, ref, path string) ([]treeEntry, error) {
	out, err := git.Output("ls-tree", "-r", "-z", "--full-tree", ref, "--", path)
	if err != nil {
		return nil, err
	}
	var entries []treeEntry
	for _, rec := range strings.Split(string(out), "\x00") {
		if rec == "" {
			continue
		}
		meta, p, ok := strings.Cut(rec, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 {
			return nil, fmt.Errorf("unexpected ls-tree output %q", rec)
		}
		entries = append(entries, treeEntry{mode: fields[0], kind: fields[1], object: fields[2], path: p})
	}
	return entries, nil
}

// writeBlobs reads every file through one `git cat-file --batch` process and
// writes it under dir.
func writeBlobs(git gitexec.Runner, dir string, files []treeEntry) error {
	if len(files) == 0 {
		return nil
	}
	// Cancelling kills git, so an early return cannot leave Wait blocked on a
	// process that is still writing to a pipe nobody reads.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd, err := git.Command(ctx, "cat-file", "--batch")
	if err != nil {
		return err
	}
	var in strings.Builder
	for _, f := range files {
		in.WriteString(f.object + "\n")
	}
	cmd.Stdin = strings.NewReader(in.String())
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	waited := false
	defer func() {
		if !waited {
			cancel()
			_ = cmd.Wait()
		}
	}()
	rd := bufio.NewReader(stdout)
	for _, f := range files {
		header, err := rd.ReadString('\n')
		if err != nil {
			return fmt.Errorf("cat-file --batch: %w", err)
		}
		fields := strings.Fields(header)
		if len(fields) != 3 || fields[0] != f.object || fields[1] != "blob" {
			return fmt.Errorf("cat-file --batch: unexpected header %q for %s", strings.TrimSpace(header), f.path)
		}
		size, err := strconv.ParseInt(fields[2], 10, 64)
		if err != nil || size < 0 {
			return fmt.Errorf("cat-file --batch: bad size in %q", strings.TrimSpace(header))
		}
		if size > maxBlobBytes {
			return fmt.Errorf("%s at the trusted commit is %d bytes, over the %d-byte limit for a Canon file", f.path, size, maxBlobBytes)
		}
		data := make([]byte, size+1) // the content, then a newline
		if _, err := io.ReadFull(rd, data); err != nil {
			return fmt.Errorf("cat-file --batch: %w", err)
		}
		target := filepath.Join(dir, filepath.FromSlash(f.path))
		if err := safepath.Check(dir, target); err != nil {
			return err
		}
		if err := statepath.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		if err := statepath.WriteFile(target, data[:size], 0o600); err != nil {
			return err
		}
	}
	waited = true
	return cmd.Wait()
}

// checkRef refuses a revision that git could read as an option, or as more
// than one revision, before it reaches git.
func checkRef(ref string) error {
	if err := gitexec.CheckRevision(ref); err != nil {
		return fmt.Errorf("--canon-ref %q is not a valid revision: %w", ref, err)
	}
	return nil
}

// plainRelative reports whether p is a relative slash path with no empty, ".",
// or ".." component, so that joining it under a directory stays there.
func plainRelative(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || path.Clean(p) != p {
		return false
	}
	for _, c := range strings.Split(p, "/") {
		if c == "" || c == "." || c == ".." {
			return false
		}
	}
	return true
}

func unsafeEntry(p, reason, why string) model.Issue {
	return model.Issue{
		Severity: model.SeverityError,
		Code:     CodeUnsafeEntry,
		Message:  fmt.Sprintf("%s at the trusted commit %s, so it is not loaded as Canon", p, why),
		Path:     p,
		Facts:    &model.Facts{File: p, Reason: reason},
	}
}
