package testkit

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
)

// HostileVectors names each command a hostile repository configures. Each one
// creates a marker file named after it when git runs it.
var HostileVectors = []string{"fsmonitor", "external-diff", "textconv"}

// HostileRepo is a committed repository whose local git configuration names a
// command for each of HostileVectors, with working-tree changes that make git
// run them: a plain `git status` runs the file-system monitor, a plain
// `git diff` runs the external diff driver, and a plain
// `git diff --no-ext-diff -- data.bin` runs the textconv filter
// (OKF-GRGF6NN9NVWE REQ-205).
type HostileRepo struct {
	*GitRepo
	markers string
}

// NewHostileRepo builds the repository. It skips on Windows, where the
// configured commands would need to be batch files.
func NewHostileRepo(t testing.TB) *HostileRepo {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("hostile git commands are shell scripts")
	}
	r := NewGitRepo(t)
	r.Commit("seed", map[string]string{
		".gitattributes": "data.bin diff=tc\n",
		"notes.txt":      "one\n",
		"data.bin":       "first\n",
	})
	r.Commit("change both", map[string]string{"notes.txt": "two\n", "data.bin": "second\n"})

	h := &HostileRepo{GitRepo: r, markers: t.TempDir()}
	scripts := t.TempDir()
	script := func(vector, body string) string {
		p := filepath.Join(scripts, vector)
		marker := filepath.Join(h.markers, vector)
		if err := os.WriteFile(p, []byte("#!/bin/sh\ntouch '"+marker+"'\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	r.Git("config", "core.fsmonitor", script("fsmonitor", "exit 1\n"))
	r.Git("config", "diff.external", script("external-diff", "exit 0\n"))
	r.Git("config", "diff.tc.textconv", script("textconv", "cat \"$1\"\n"))
	r.Write(map[string]string{"notes.txt": "three\n", "data.bin": "third\n"})
	return h
}

// Triggered returns the vectors whose command ran, sorted.
func (h *HostileRepo) Triggered() []string {
	entries, _ := os.ReadDir(h.markers)
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

// Reset removes every marker, so the next check sees only new runs.
func (h *HostileRepo) Reset() {
	entries, _ := os.ReadDir(h.markers)
	for _, e := range entries {
		_ = os.Remove(filepath.Join(h.markers, e.Name()))
	}
}
