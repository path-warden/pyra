package lifecycle

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type UninstallPlan struct {
	Root     string   `json:"root"`
	Remove   []string `json:"remove"`
	Retained []string `json:"retained"`
}

var ErrCanonPath = errors.New("Canon paths cannot be selected for uninstall")

var ownedIntelligence = []string{".pyra/intelligence", ".pyra/intelligence.json", ".pyra/intelligence.yaml", ".pyra/intelligence.yml", ".pyra/intelligence.toml", ".pyra/credentials", ".pyra/credentials.json"}

func PlanUninstall(root string) (UninstallPlan, error) {
	abs, e := filepath.Abs(root)
	if e != nil {
		return UninstallPlan{}, e
	}
	abs, e = filepath.EvalSymlinks(abs)
	if e != nil {
		return UninstallPlan{}, e
	}
	p := UninstallPlan{Root: abs}
	for _, rel := range ownedIntelligence {
		if isCanonRelative(rel) {
			return UninstallPlan{}, ErrCanonPath
		}
		full := filepath.Join(abs, rel)
		info, e := os.Lstat(full)
		if e != nil {
			if os.IsNotExist(e) {
				continue
			}
			return p, e
		}
		if info.Mode()&os.ModeSymlink != 0 {
			p.Retained = append(p.Retained, rel)
			continue
		}
		if info.IsDir() {
			e = filepath.WalkDir(full, func(path string, d os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				r, _ := filepath.Rel(abs, path)
				if d.Type()&os.ModeSymlink != 0 {
					p.Retained = append(p.Retained, r)
					return filepath.SkipDir
				}
				p.Remove = append(p.Remove, r)
				return nil
			})
			if e != nil {
				return p, e
			}
		} else {
			p.Remove = append(p.Remove, rel)
		}
	}
	return p, nil
}
func (p UninstallPlan) Apply() error {
	for i := len(p.Remove) - 1; i >= 0; i-- {
		rel := p.Remove[i]
		if isCanonRelative(rel) || filepath.IsAbs(rel) {
			return ErrCanonPath
		}
		full := filepath.Join(p.Root, rel)
		if !within(p.Root, full) {
			return ErrCanonPath
		}
		info, e := os.Lstat(full)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return e
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("refusing to remove symlink")
		}
		if e = os.Remove(full); e != nil {
			if info.IsDir() && errors.Is(e, syscall.ENOTEMPTY) {
				continue
			}
			return e
		}
	}
	return nil
}
func isCanonRelative(rel string) bool {
	clean := filepath.ToSlash(filepath.Clean(rel))
	return clean == "canon" || strings.HasPrefix(clean, "canon/") || clean == ".pyra/canon" || strings.HasPrefix(clean, ".pyra/canon/")
}
func within(root, p string) bool {
	r, _ := filepath.Abs(root)
	x, _ := filepath.Abs(p)
	rel, e := filepath.Rel(r, x)
	return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
