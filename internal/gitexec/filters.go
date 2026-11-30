package gitexec

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Filters (filter.<driver>.clean, .smudge, .process) are defined per driver
// name and selected by an attribute, so no single setting turns them off.
// Before each command the runner reads the repository's filter settings, which
// runs nothing, and overrides every driver it finds with empty commands. Git
// treats an empty filter command as no filter (REQ-202, REQ-205, as amended).
//
// The probe and the command are separate processes. A process that rewrites
// .git/config between them can define a filter the probe did not see, so this
// protects a repository that nothing writes while Pyra reads it.

// filterProbe matches the filter commands to override, and the include
// directives that make a cached result unsafe. Git matches the pattern against
// the canonical key: section and variable names in lower case, the driver name
// as written.
const filterProbe = `^(filter\..+\.(clean|smudge|process)|include\.path|includeif\..+\.path)$`

// filterOverrides returns the -c pairs that disable every filter driver the
// repository configures, from the cache when it is still valid.
func (r Runner) filterOverrides(ctx context.Context) ([]string, error) {
	key, ident, cacheable := r.probeCacheKey()
	if cacheable {
		if v, ok := probeCache.get(key, ident); ok {
			return v, nil
		}
	}
	drivers, includes, err := r.probeFilters(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range drivers {
		out = append(out,
			"-c", "filter."+d+".clean=",
			"-c", "filter."+d+".smudge=",
			"-c", "filter."+d+".process=",
			"-c", "filter."+d+".required=false")
	}
	if cacheable && !includes {
		probeCache.put(key, ident, out)
	}
	return out, nil
}

// ErrUnsafeFilterName reports a filter driver whose name cannot be overridden
// on the git command line, because `-c` splits its argument at the first "=".
var ErrUnsafeFilterName = errors.New("gitexec: refusing to run git: the repository defines a filter driver whose name contains '=', which Pyra cannot disable")

// probeFilters lists the repository's filter drivers, sorted and de-duplicated,
// and reports whether its configuration has include directives.
func (r Runner) probeFilters(ctx context.Context) (drivers []string, includes bool, err error) {
	cmd := exec.CommandContext(ctx, "git", build(r.Dir, nil, []string{"config", "-z", "--get-regexp", filterProbe})...)
	cmd.Env = Environ(r.Env...)
	if processContextSet() {
		cmd.WaitDelay = processWaitDelay
	}
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			switch {
			case exit.ExitCode() == 1: // no key matched
				return nil, false, nil
			case strings.Contains(string(exit.Stderr), "not a git repository"):
				return nil, false, nil // no repository, so no filters either
			}
		}
		return nil, false, fmt.Errorf("gitexec: read filter configuration: %w", wrap([]string{"config", "--get-regexp", filterProbe}, err))
	}
	seen := map[string]bool{}
	for _, rec := range strings.Split(string(out), "\x00") {
		name, _, _ := strings.Cut(rec, "\n")
		switch {
		case name == "":
		case name == "include.path" || strings.HasPrefix(name, "includeif."):
			includes = true
		case strings.HasPrefix(name, "filter."):
			last := strings.LastIndex(name, ".")
			driver := name[len("filter."):last]
			if strings.Contains(driver, "=") {
				return nil, false, fmt.Errorf("%w: %q", ErrUnsafeFilterName, driver)
			}
			if !seen[driver] {
				seen[driver] = true
				drivers = append(drivers, driver)
			}
		}
	}
	sort.Strings(drivers)
	return drivers, includes, nil
}

// probeCacheKey identifies the configuration a probe read. A result is
// cacheable only when the runner reads the repository at Dir through its own
// .git directory: not when GIT_DIR or GIT_COMMON_DIR points elsewhere, and
// not for a linked worktree or a subdirectory, whose configuration lives in a
// file this key does not cover.
func (r Runner) probeCacheKey() (key string, ident [2]fileIdentity, ok bool) {
	for _, name := range []string{"GIT_DIR", "GIT_COMMON_DIR"} {
		if os.Getenv(name) != "" {
			return "", ident, false
		}
		for _, kv := range r.Env {
			if strings.HasPrefix(kv, name+"=") {
				return "", ident, false
			}
		}
	}
	dir, err := filepath.Abs(r.Dir)
	if err != nil {
		return "", ident, false
	}
	gitDir := filepath.Join(dir, ".git")
	if fi, err := os.Lstat(gitDir); err != nil || !fi.IsDir() {
		return "", ident, false
	}
	ident[0] = identify(filepath.Join(gitDir, "config"))
	ident[1] = identify(filepath.Join(gitDir, "config.worktree"))
	return dir + "\x00" + strings.Join(r.Env, "\x00"), ident, true
}

// fileIdentity describes a configuration file well enough to notice any write:
// a write changes its size, modification time, or change time, and a
// replacement changes its inode. The change time cannot be set by the writer.
type fileIdentity struct {
	exists     bool
	size       int64
	modNano    int64
	changeNano int64
	inode      uint64
}

func identify(path string) fileIdentity {
	fi, err := os.Stat(path)
	if err != nil {
		return fileIdentity{}
	}
	id := fileIdentity{exists: true, size: fi.Size(), modNano: fi.ModTime().UnixNano()}
	id.changeNano, id.inode = changeTimeAndInode(fi)
	return id
}

type cacheEntry struct {
	ident     [2]fileIdentity
	overrides []string
}

type filterCache struct {
	mu      sync.Mutex
	entries map[string]cacheEntry
}

var probeCache = &filterCache{entries: map[string]cacheEntry{}}

func (c *filterCache) get(key string, ident [2]fileIdentity) ([]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || e.ident != ident {
		return nil, false
	}
	return e.overrides, true
}

func (c *filterCache) put(key string, ident [2]fileIdentity, overrides []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = cacheEntry{ident: ident, overrides: overrides}
}
