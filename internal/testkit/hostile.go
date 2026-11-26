package testkit

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
	"time"
)

// HostileVectors names each command a hostile repository configures. Each one
// creates a marker file named after it when git runs it.
var HostileVectors = []string{
	"fsmonitor", "external-diff", "textconv",
	"clean-filter", "process-filter", "included-clean-filter", "submodule-clean-filter",
	"signature",
}

// HostileControls is, for each vector, a plain git command that runs it. A test
// runs the control first, so that it proves the vector is live on the git
// version under test before it proves that Pyra does not trigger it.
var HostileControls = map[string][]string{
	"fsmonitor":              {"status"},
	"external-diff":          {"diff"},
	"textconv":               {"diff", "--no-ext-diff", "--", "data.bin"},
	"clean-filter":           {"status"},
	"process-filter":         {"status"},
	"included-clean-filter":  {"status"},
	"submodule-clean-filter": {"status"},
	"signature":              {"log", "-1", "--format=%H", "signed"},
}

// HostileRepo is a committed repository whose local git configuration names a
// command for each of HostileVectors, with working-tree changes that make git
// run them (OKF-GRGF6NN9NVWE REQ-205, as amended). Its configuration also sets
// color.ui=always.
//
//   - fsmonitor, external-diff, textconv: core.fsmonitor, diff.external, and a
//     textconv driver for data.bin.
//   - clean-filter, process-filter: filter drivers for clean.txt and
//     process.txt, whose working-tree copies differ from the index with the
//     same size, so git must run the filter to compare them.
//   - included-clean-filter: the same, for a driver defined in a file that
//     .git/config includes.
//   - submodule-clean-filter: the same, inside the submodule "mod", whose
//     own configuration defines the driver.
//   - signature: branch "signed" points at a hand-written commit with a
//     forged signature, and log.showSignature with gpg.program are set.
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
	h := &HostileRepo{markers: t.TempDir()}
	scripts := t.TempDir()
	script := func(vector, body string) string {
		p := filepath.Join(scripts, vector)
		marker := filepath.Join(h.markers, vector)
		if err := os.WriteFile(p, []byte("#!/bin/sh\ntouch '"+marker+"'\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}

	sub := NewGitRepo(t)
	sub.Commit("seed", map[string]string{".gitattributes": "inner.txt filter=sub\n", "inner.txt": "inner-1\n"})

	r := NewGitRepo(t)
	h.GitRepo = r
	r.Commit("seed", map[string]string{
		".gitattributes": "data.bin diff=tc\nclean.txt filter=cl\nprocess.txt filter=pr\nincluded.txt filter=inc\n",
		"notes.txt":      "one\n",
		"data.bin":       "first\n",
		"clean.txt":      "clean-1\n",
		"process.txt":    "process-1\n",
		"included.txt":   "included-1\n",
	})
	r.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", sub.Root, "mod")
	r.Commit("change and add the submodule", map[string]string{"notes.txt": "two\n", "data.bin": "second\n"})

	tree := r.Git("rev-parse", "HEAD^{tree}")
	forged := filepath.Join(scripts, "forged-commit")
	body := "tree " + tree + "\nauthor Pyra Fixture <fixture@pyra.invalid> 0 +0000\ncommitter Pyra Fixture <fixture@pyra.invalid> 0 +0000\n" +
		"gpgsig -----BEGIN PGP SIGNATURE-----\n \n forged\n -----END PGP SIGNATURE-----\n\nforged signature\n"
	if err := os.WriteFile(forged, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	r.Git("update-ref", "refs/heads/signed", r.Git("hash-object", "-t", "commit", "-w", forged))

	include := filepath.Join(scripts, "included.gitconfig")
	if err := os.WriteFile(include, []byte("[filter \"inc\"]\n\tclean = "+script("included-clean-filter", "cat\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, kv := range [][2]string{
		{"core.fsmonitor", script("fsmonitor", "exit 1\n")},
		{"diff.external", script("external-diff", "exit 0\n")},
		{"diff.tc.textconv", script("textconv", "cat \"$1\"\n")},
		{"filter.cl.clean", script("clean-filter", "cat\n")},
		{"filter.pr.process", script("process-filter", "exit 1\n")},
		{"include.path", include},
		{"log.showSignature", "true"},
		{"gpg.program", script("signature", "exit 1\n")},
		{"color.ui", "always"},
	} {
		r.Git("config", kv[0], kv[1])
	}
	r.Git("-C", "mod", "config", "filter.sub.clean", script("submodule-clean-filter", "cat\n"))

	r.Write(map[string]string{"notes.txt": "three\n", "data.bin": "third\n"})
	// Same size as the committed content, with an old modification time: git
	// cannot tell the files apart from the index without running the filter.
	sameSize(t, r.Root, "clean.txt", "clean-2\n")
	sameSize(t, r.Root, "process.txt", "process-2\n")
	sameSize(t, r.Root, "included.txt", "included-2\n")
	sameSize(t, r.Root, "mod/inner.txt", "inner-2\n")
	return h
}

func sameSize(t testing.TB, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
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

// Markers records which hostile commands ran.
type Markers struct{ dir string }

// Triggered returns the vectors whose command ran, sorted.
func (m *Markers) Triggered() []string {
	entries, _ := os.ReadDir(m.dir)
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

// ArmHostile configures r as an attacker who can write its .git/config and its
// working tree would: a file-system monitor, an external diff driver, and a
// textconv and clean filter applied to every file through .gitattributes. Each
// creates a marker when it runs. A pipeline test runs Pyra on r and asserts
// that no marker appears.
func ArmHostile(t testing.TB, r *GitRepo) *Markers {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("hostile git commands are shell scripts")
	}
	m := &Markers{dir: t.TempDir()}
	scripts := t.TempDir()
	script := func(vector, body string) string {
		p := filepath.Join(scripts, vector)
		if err := os.WriteFile(p, []byte("#!/bin/sh\ntouch '"+filepath.Join(m.dir, vector)+"'\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, kv := range [][2]string{
		{"core.fsmonitor", script("fsmonitor", "exit 1\n")},
		{"diff.external", script("external-diff", "exit 0\n")},
		{"diff.hostile.textconv", script("textconv", "cat \"$1\"\n")},
		{"filter.hostile.clean", script("clean-filter", "cat\n")},
	} {
		r.Git("config", kv[0], kv[1])
	}
	r.Write(map[string]string{".gitattributes": "* diff=hostile filter=hostile\n"})
	return m
}

// Reset removes every marker, so the next check sees only new runs.
func (m *Markers) Reset() {
	entries, _ := os.ReadDir(m.dir)
	for _, e := range entries {
		_ = os.Remove(filepath.Join(m.dir, e.Name()))
	}
}
