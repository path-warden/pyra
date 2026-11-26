// Package safepath provides repository-confined filesystem mutations.
package safepath

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/chasedputnam/pyra/internal/statepath"
)

var ErrUnsafePath = errors.New("unsafe repository path")

// Check rejects targets outside root and every existing symlink component.
func Check(root, target string) error {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	rootAbs = filepath.Clean(rootAbs)
	if info, statErr := os.Lstat(rootAbs); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: root is a symlink: %s", ErrUnsafePath, rootAbs)
		}
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	targetAbs = filepath.Clean(targetAbs)
	rel, err := filepath.Rel(rootAbs, targetAbs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: %s escapes %s", ErrUnsafePath, targetAbs, rootAbs)
	}
	current := rootAbs
	if rel == "." {
		rel = ""
	}
	for _, component := range strings.Split(rel, string(filepath.Separator)) {
		if component == "" {
			continue
		}
		current = filepath.Join(current, component)
		info, statErr := os.Lstat(current)
		if os.IsNotExist(statErr) {
			continue
		}
		if statErr != nil {
			return statErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink component %s", ErrUnsafePath, current)
		}
	}
	return nil
}

// EnsureDir creates a directory only after and before validating its path.
func EnsureDir(root, dir string, perm os.FileMode) error {
	if err := Check(root, dir); err != nil {
		return err
	}
	if err := statepath.MkdirAll(dir, perm); err != nil {
		return err
	}
	return Check(root, dir)
}

// AtomicWrite replaces a regular file without following repository symlinks.
func AtomicWrite(root, path string, data []byte, filePerm, dirPerm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := EnsureDir(root, dir, dirPerm); err != nil {
		return err
	}
	if err := Check(root, path); err != nil {
		return err
	}
	tmp, err := statepath.CreateTemp(dir, ".pyra-write-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = statepath.Remove(tmpPath) }()
	if err = tmp.Chmod(filePerm); err == nil {
		_, err = tmp.Write(data)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = Check(root, path); err != nil {
		return err
	}
	return statepath.Rename(tmpPath, path)
}
