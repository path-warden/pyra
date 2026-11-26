package statepath

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// forbiddenWrites are the os and io/ioutil functions that change the
// filesystem. Production code calls the wrappers in this package instead.
var forbiddenWrites = map[string]map[string]bool{
	"os": {
		"WriteFile": true, "MkdirAll": true, "Mkdir": true, "Create": true, "OpenFile": true,
		"Rename": true, "Remove": true, "RemoveAll": true, "MkdirTemp": true, "CreateTemp": true,
		"Chmod": true, "Chtimes": true, "Chown": true, "Lchown": true, "Symlink": true, "Link": true,
		"Truncate": true,
	},
	"io/ioutil": {"WriteFile": true, "TempDir": true, "TempFile": true},
}

// writeGuardExempt may write directly: this package, and testkit, which builds
// test fixtures.
var writeGuardExempt = []string{"internal/statepath", "internal/testkit"}

// TestNoDirectFilesystemWrites fails when production code changes the
// filesystem other than through this package (REQ-702). The import name of each
// package is resolved per file, so an aliased import is caught too.
func TestNoDirectFilesystemWrites(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	var violations []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(strings.TrimPrefix(path, root+string(filepath.Separator)))
		if d.IsDir() {
			if name := d.Name(); path != root && (name == "testdata" || name == "node_modules" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			for _, ex := range writeGuardExempt {
				if rel == ex {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			violations = append(violations, directWrites(t, path, rel)...)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range violations {
		t.Errorf("%s: write through internal/statepath, not os or io/ioutil", v)
	}
}

func directWrites(t *testing.T, path, rel string) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", rel, err)
	}
	names := map[string]map[string]bool{} // local import name → forbidden functions
	for _, imp := range file.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		fns, ok := forbiddenWrites[p]
		if !ok {
			continue
		}
		name := filepath.Base(p)
		if imp.Name != nil {
			name = imp.Name.Name
		}
		names[name] = fns
	}
	if len(names) == 0 {
		return nil
	}
	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Obj != nil { // pkg.Obj is set for a local variable, not a package
			return true
		}
		if names[pkg.Name][sel.Sel.Name] {
			out = append(out, rel+":"+strconv.Itoa(fset.Position(sel.Pos()).Line)+": "+pkg.Name+"."+sel.Sel.Name)
		}
		return true
	})
	return out
}

// TestWriteGuardFindsDirectWrites keeps the guard honest: it must flag each
// form it claims to catch, including a function value rather than a call.
func TestWriteGuardFindsDirectWrites(t *testing.T) {
	src := `package p

import (
	fsos "os"
	"io/ioutil"
)

func a() { _ = fsos.WriteFile("x", nil, 0) }
func b() { _ = ioutil.WriteFile("x", nil, 0) }
func c() { f := fsos.RemoveAll; _ = f }
func d() { _, _ = fsos.ReadFile("x") }
`
	path := filepath.Join(t.TempDir(), "p.go")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	got := directWrites(t, path, "p.go")
	want := []string{"p.go:8: fsos.WriteFile", "p.go:9: ioutil.WriteFile", "p.go:10: fsos.RemoveAll"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("guard found %v, want %v", got, want)
	}
}
