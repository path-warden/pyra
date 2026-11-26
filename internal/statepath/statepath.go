// Package statepath says where Pyra keeps its state, and is the only way Pyra
// writes to the filesystem (OKF-GRGF6NN9NVWE Requirement 7).
//
// State normally lives in <repository>/.pyra. With PYRA_STATE_DIR set, it lives
// in a directory under that path keyed by the repository, so Pyra creates
// nothing in the repository it reads (REQ-701).
//
// Every filesystem write in Pyra's production code goes through the wrappers in
// this package, which a guard test enforces. In read-only mode (--read-only or
// PYRA_READ_ONLY=1) each wrapper refuses, with an error wrapping ErrReadOnly,
// unless the path is an output the caller named or lies inside a temporary
// directory this package made (REQ-702, REQ-703, as amended). Leftovers lists
// the temporary paths that still exist, so the CLI can fail a read-only command
// that did not clean up after itself (REQ-705).
//
// The package imports only the standard library, so the Canon authority path
// may use it (REQ-1603).
package statepath

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Environment variables.
const (
	StateDirEnv = "PYRA_STATE_DIR"
	ReadOnlyEnv = "PYRA_READ_ONLY"
)

// ErrReadOnly is wrapped by every write refused in read-only mode.
var ErrReadOnly = errors.New("read-only mode")

// WriteError is a write refused in read-only mode. It names the operation and
// the path (REQ-703).
type WriteError struct {
	Op   string
	Path string
}

func (e *WriteError) Error() string {
	return fmt.Sprintf("read-only mode: refusing to %s %s", e.Op, e.Path)
}

func (e *WriteError) Unwrap() error { return ErrReadOnly }

var (
	mu       sync.Mutex
	readOnly bool
	outputs  []string
	temps    = map[string]bool{}
)

// SetReadOnly turns read-only mode on or off for this process. The
// PYRA_READ_ONLY=1 environment variable turns it on regardless.
func SetReadOnly(on bool) {
	mu.Lock()
	defer mu.Unlock()
	readOnly = on
}

// ReadOnly reports whether read-only mode is on.
func ReadOnly() bool {
	mu.Lock()
	defer mu.Unlock()
	return readOnly || os.Getenv(ReadOnlyEnv) == "1"
}

// AllowOutput registers a path the caller named, such as an --evidence or
// --out target, that a read-only command may write. A directory allows
// everything under it.
func AllowOutput(path string) {
	mu.Lock()
	defer mu.Unlock()
	outputs = append(outputs, clean(path))
}

// Key returns the state-directory key for a repository: the first 16 hex
// characters of the SHA-256 of its symlink-resolved absolute path.
func Key(repoRoot string) string {
	sum := sha256.Sum256([]byte(resolve(repoRoot)))
	return hex.EncodeToString(sum[:])[:16]
}

// Dir returns the directory holding Pyra's state for the repository at
// repoRoot: <repoRoot>/.pyra, or <PYRA_STATE_DIR>/<Key> when that is set.
func Dir(repoRoot string) string {
	if base := os.Getenv(StateDirEnv); base != "" {
		return filepath.Join(clean(base), Key(repoRoot))
	}
	return filepath.Join(repoRoot, ".pyra")
}

// Intelligence returns a path under the repository's intelligence state.
func Intelligence(repoRoot string, parts ...string) string {
	return filepath.Join(append([]string{Dir(repoRoot), "intelligence"}, parts...)...)
}

// Excludes returns the git pathspecs that hide Pyra's state from a
// working-tree status of repoRoot: always .pyra, and the state directory too
// when PYRA_STATE_DIR places it inside the tree.
func Excludes(repoRoot string) []string {
	out := []string{":(exclude).pyra"}
	if os.Getenv(StateDirEnv) == "" {
		return out
	}
	rel, err := filepath.Rel(resolve(repoRoot), resolve(Dir(repoRoot)))
	if err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
		out = append(out, ":(exclude)"+filepath.ToSlash(rel))
	}
	return out
}

// Leftovers returns, sorted, the temporary files and directories this package
// created that still exist.
func Leftovers() []string {
	mu.Lock()
	defer mu.Unlock()
	var out []string
	for p := range temps {
		if _, err := os.Lstat(p); err == nil {
			out = append(out, p)
		} else {
			delete(temps, p)
		}
	}
	sort.Strings(out)
	return out
}

// check refuses op on path in read-only mode unless it is allowed.
func check(op, path string) error {
	if !ReadOnly() {
		return nil
	}
	p := clean(path)
	mu.Lock()
	defer mu.Unlock()
	for _, o := range outputs {
		if within(o, p) {
			return nil
		}
	}
	for t := range temps {
		if within(t, p) {
			return nil
		}
	}
	return &WriteError{Op: op, Path: path}
}

// tempParentAllowed reports whether a temporary file may be created in dir:
// always outside read-only mode, and in read-only mode only directly in the
// operating system's temporary directory, or in an allowed path. "Directly"
// matters: repositories often live under the temporary directory themselves,
// and a temporary file inside one would change the tree being read.
func tempParentAllowed(op, dir string) error {
	if !ReadOnly() {
		return nil
	}
	if dir == "" || clean(dir) == clean(os.TempDir()) || resolve(dir) == resolve(os.TempDir()) {
		return nil
	}
	return check(op, dir)
}

func register(path string) {
	mu.Lock()
	defer mu.Unlock()
	temps[clean(path)] = true
}

func unregister(path string) {
	mu.Lock()
	defer mu.Unlock()
	delete(temps, clean(path))
}

// WriteFile is os.WriteFile.
func WriteFile(path string, data []byte, perm fs.FileMode) error {
	if err := check("write", path); err != nil {
		return err
	}
	return os.WriteFile(path, data, perm)
}

// MkdirAll is os.MkdirAll. A directory that already exists needs no write, so
// read-only mode allows it.
func MkdirAll(path string, perm fs.FileMode) error {
	if fi, err := os.Stat(path); err == nil && fi.IsDir() {
		return nil
	}
	if err := check("create directory", path); err != nil {
		return err
	}
	return os.MkdirAll(path, perm)
}

// Mkdir is os.Mkdir.
func Mkdir(path string, perm fs.FileMode) error {
	if err := check("create directory", path); err != nil {
		return err
	}
	return os.Mkdir(path, perm)
}

// Create is os.Create.
func Create(path string) (*os.File, error) {
	if err := check("create", path); err != nil {
		return nil, err
	}
	return os.Create(path)
}

// writeFlags are the os.OpenFile flags that can change the filesystem.
const writeFlags = os.O_WRONLY | os.O_RDWR | os.O_CREATE | os.O_TRUNC | os.O_APPEND

// OpenFile is os.OpenFile. A read-only open is always allowed.
func OpenFile(path string, flag int, perm fs.FileMode) (*os.File, error) {
	if flag&writeFlags != 0 {
		if err := check("open for writing", path); err != nil {
			return nil, err
		}
	}
	return os.OpenFile(path, flag, perm)
}

// Rename is os.Rename.
func Rename(oldpath, newpath string) error {
	if err := check("rename", oldpath); err != nil {
		return err
	}
	if err := check("rename to", newpath); err != nil {
		return err
	}
	return os.Rename(oldpath, newpath)
}

// Remove is os.Remove. Removing a path that does not exist needs no write.
func Remove(path string) error {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return os.Remove(path)
	}
	if err := check("remove", path); err != nil {
		return err
	}
	err := os.Remove(path)
	if err == nil {
		unregister(path)
	}
	return err
}

// RemoveAll is os.RemoveAll. Removing a path that does not exist needs no
// write.
func RemoveAll(path string) error {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := check("remove", path); err != nil {
		return err
	}
	err := os.RemoveAll(path)
	if err == nil {
		unregister(path)
	}
	return err
}

// MkdirTemp is os.MkdirTemp. The directory is recorded, writes inside it are
// allowed in read-only mode, and Leftovers reports it until it is removed.
func MkdirTemp(dir, pattern string) (string, error) {
	if err := tempParentAllowed("create a temporary directory in", dir); err != nil {
		return "", err
	}
	p, err := os.MkdirTemp(dir, pattern)
	if err == nil {
		register(p)
	}
	return p, err
}

// CreateTemp is os.CreateTemp. The file is recorded like MkdirTemp's
// directory.
func CreateTemp(dir, pattern string) (*os.File, error) {
	if err := tempParentAllowed("create a temporary file in", dir); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, pattern)
	if err == nil {
		register(f.Name())
	}
	return f, err
}

// Chmod is os.Chmod.
func Chmod(path string, mode fs.FileMode) error {
	if err := check("change the mode of", path); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

// Symlink is os.Symlink.
func Symlink(oldname, newname string) error {
	if err := check("create a link at", newname); err != nil {
		return err
	}
	return os.Symlink(oldname, newname)
}

func clean(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return filepath.Clean(a)
	}
	return filepath.Clean(p)
}

// resolve is clean with symlinks resolved as far as the path exists, so that
// /var and /private/var on macOS compare equal.
func resolve(p string) string {
	c := clean(p)
	if r, err := filepath.EvalSymlinks(c); err == nil {
		return r
	}
	dir, base := filepath.Split(c)
	if dir == c || dir == "" {
		return c
	}
	return filepath.Join(resolve(strings.TrimSuffix(dir, string(filepath.Separator))), base)
}

// within reports whether child is parent or lies under it.
func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// IsStateDir reports whether dir holds Pyra state for repoRoot when
// PYRA_STATE_DIR places it inside the tree: the repository's own state
// directory, or the PYRA_STATE_DIR base that holds every repository's. A
// directory walk skips it, as it skips .pyra by name. It is always false when
// PYRA_STATE_DIR is unset.
func IsStateDir(repoRoot, dir string) bool {
	base := os.Getenv(StateDirEnv)
	if base == "" {
		return false
	}
	d := resolve(dir)
	return d == resolve(base) || d == resolve(Dir(repoRoot))
}

// Confine returns the directory that confines writes to the repository's
// state, for internal/safepath, which refuses a target outside its root: the
// repository itself, where .pyra lives by default, or the repository's state
// directory when PYRA_STATE_DIR places the state outside it (REQ-701).
func Confine(repoRoot string) string {
	if os.Getenv(StateDirEnv) != "" {
		return Dir(repoRoot)
	}
	return repoRoot
}
