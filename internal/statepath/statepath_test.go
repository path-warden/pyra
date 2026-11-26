package statepath

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// enterReadOnly turns read-only mode on for one test and resets the registries.
func enterReadOnly(t *testing.T) {
	t.Helper()
	SetReadOnly(true)
	t.Cleanup(func() {
		SetReadOnly(false)
		mu.Lock()
		outputs = nil
		temps = map[string]bool{}
		mu.Unlock()
	})
}

func TestDirDefaultsToDotPyra(t *testing.T) {
	t.Setenv(StateDirEnv, "")
	if got, want := Dir("/repo"), filepath.Join("/repo", ".pyra"); got != want {
		t.Fatalf("Dir = %s, want %s", got, want)
	}
	if got, want := Intelligence("/repo", "triage.json"), filepath.Join("/repo", ".pyra", "intelligence", "triage.json"); got != want {
		t.Fatalf("Intelligence = %s, want %s", got, want)
	}
	if got := Excludes("/repo"); !slices.Equal(got, []string{":(exclude).pyra"}) {
		t.Fatalf("Excludes = %v", got)
	}
}

func TestDirUnderStateDirIsKeyedByResolvedPath(t *testing.T) {
	base := t.TempDir()
	t.Setenv(StateDirEnv, base)
	repo := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	if Dir(repo) != Dir(link) {
		t.Fatal("a repository reached through a symlink must have the same state directory")
	}
	if !strings.HasPrefix(Dir(repo), base) || len(filepath.Base(Dir(repo))) != 16 {
		t.Fatalf("Dir = %s, want %s/<16 hex>", Dir(repo), base)
	}
	if Dir(repo) == Dir(t.TempDir()) {
		t.Fatal("two repositories share a state directory")
	}
}

func TestExcludesAddsAStateDirInsideTheTree(t *testing.T) {
	repo := t.TempDir()
	t.Setenv(StateDirEnv, filepath.Join(repo, "state"))
	got := Excludes(repo)
	if len(got) != 2 || got[1] != ":(exclude)state/"+Key(repo) {
		t.Fatalf("Excludes = %v, want .pyra and state/<key>", got)
	}
}

func TestReadOnlyRefusesWritesAndNamesThem(t *testing.T) {
	enterReadOnly(t)
	dir := t.TempDir() // made by the testing package, not registered
	target := filepath.Join(dir, "state.json")
	err := WriteFile(target, []byte("x"), 0o600)
	var we *WriteError
	if !errors.As(err, &we) || !errors.Is(err, ErrReadOnly) || we.Path != target {
		t.Fatalf("err = %v, want a *WriteError for %s wrapping ErrReadOnly", err, target)
	}
	if _, statErr := os.Stat(target); statErr == nil {
		t.Fatal("the refused write happened")
	}
	for name, op := range map[string]func() error{
		"MkdirAll":  func() error { return MkdirAll(filepath.Join(dir, "a", "b"), 0o755) },
		"Create":    func() error { _, e := Create(target); return e },
		"OpenFile":  func() error { _, e := OpenFile(target, os.O_CREATE|os.O_WRONLY, 0o600); return e },
		"Rename":    func() error { return Rename(dir, dir+".x") },
		"Chmod":     func() error { return Chmod(dir, 0o700) },
		"Symlink":   func() error { return Symlink(dir, filepath.Join(dir, "l")) },
		"Remove":    func() error { return Remove(dir) },
		"RemoveAll": func() error { return RemoveAll(dir) },
		"CreateTemp in a repository": func() error {
			_, e := CreateTemp(dir, "x")
			return e
		},
	} {
		if err := op(); !errors.Is(err, ErrReadOnly) {
			t.Errorf("%s: err = %v, want ErrReadOnly", name, err)
		}
	}
}

func TestReadOnlyAllowsWhatNeedsNoWrite(t *testing.T) {
	enterReadOnly(t)
	dir := t.TempDir()
	if err := MkdirAll(dir, 0o755); err != nil {
		t.Errorf("MkdirAll of an existing directory: %v", err)
	}
	if err := RemoveAll(filepath.Join(dir, "missing")); err != nil {
		t.Errorf("RemoveAll of a missing path: %v", err)
	}
	f, err := OpenFile(dir, os.O_RDONLY, 0)
	if err != nil {
		t.Errorf("OpenFile read-only: %v", err)
	} else {
		_ = f.Close()
	}
}

func TestReadOnlyAllowsNamedOutputs(t *testing.T) {
	enterReadOnly(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "evidence.json")
	AllowOutput(file)
	if err := WriteFile(file, []byte("{}"), 0o600); err != nil {
		t.Fatalf("named output file: %v", err)
	}
	out := filepath.Join(dir, "bundle")
	AllowOutput(out)
	if err := MkdirAll(filepath.Join(out, "docs"), 0o755); err != nil {
		t.Fatalf("under a named output directory: %v", err)
	}
	if err := WriteFile(filepath.Join(dir, "other.json"), nil, 0o600); !errors.Is(err, ErrReadOnly) {
		t.Fatal("a sibling of a named output must still be refused")
	}
}

func TestReadOnlyAllowsTrackedTemporaryFiles(t *testing.T) {
	enterReadOnly(t)
	tmp, err := MkdirTemp("", "pyra-test-*")
	if err != nil {
		t.Fatalf("MkdirTemp in the OS temporary directory: %v", err)
	}
	if err := WriteFile(filepath.Join(tmp, "canon.md"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write inside a tracked temporary directory: %v", err)
	}
	f, err := CreateTemp("", "pyra-test-*")
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if got := Leftovers(); !slices.Contains(got, filepath.Clean(tmp)) || !slices.Contains(got, filepath.Clean(f.Name())) {
		t.Fatalf("Leftovers = %v, want both temporary paths", got)
	}
	if err := RemoveAll(tmp); err != nil {
		t.Fatal(err)
	}
	if err := Remove(f.Name()); err != nil {
		t.Fatal(err)
	}
	if got := Leftovers(); len(got) != 0 {
		t.Fatalf("Leftovers after cleanup = %v", got)
	}
}

func TestWritesPassWhenNotReadOnly(t *testing.T) {
	SetReadOnly(false)
	t.Setenv(ReadOnlyEnv, "")
	p := filepath.Join(t.TempDir(), "a", "b.json")
	if err := MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadOnlyFromEnvironment(t *testing.T) {
	SetReadOnly(false)
	t.Setenv(ReadOnlyEnv, "1")
	if !ReadOnly() {
		t.Fatal("PYRA_READ_ONLY=1 must turn read-only mode on")
	}
}

// TestImportsOnlyTheStandardLibrary keeps the package usable from the Canon
// authority path, which writes Canon files through it (REQ-1603).
func TestImportsOnlyTheStandardLibrary(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}",
		"github.com/chasedputnam/pyra/internal/statepath").Output()
	if err != nil {
		t.Skipf("go list unavailable: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if dep != "github.com/chasedputnam/pyra/internal/statepath" {
			t.Errorf("statepath must import only the standard library, found %s", dep)
		}
	}
}
