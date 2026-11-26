package gitexec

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

// guardExempt holds the directories that may start git without this package:
// gitexec itself, and testkit, whose fixture builders run git to set up
// repositories for tests rather than to read them for Pyra.
var guardExempt = []string{"internal/gitexec", "internal/testkit"}

// TestNoDirectGitInvocation fails when production code starts git, or looks
// git up on PATH, other than through this package (REQ-206). It parses every
// non-test Go file in the module and reports each exec.Command,
// exec.CommandContext, or exec.LookPath call whose program argument is the
// string "git", or a constant declared as "git" in the same file. The import
// name of os/exec is resolved per file, so an aliased import is caught too.
func TestNoDirectGitInvocation(t *testing.T) {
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
			if name := d.Name(); name == ".git" || name == "testdata" || name == "node_modules" || strings.HasPrefix(name, ".") && path != root {
				return filepath.SkipDir
			}
			for _, ex := range guardExempt {
				if rel == ex {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		violations = append(violations, directGitCalls(t, path, rel)...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range violations {
		t.Errorf("%s: start git through internal/gitexec, not os/exec", v)
	}
}

func directGitCalls(t *testing.T, path, rel string) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", rel, err)
	}
	execName := ""
	for _, imp := range file.Imports {
		if p, _ := strconv.Unquote(imp.Path.Value); p == "os/exec" {
			execName = "exec"
			if imp.Name != nil {
				execName = imp.Name.Name
			}
		}
	}
	if execName == "" || execName == "_" {
		return nil
	}
	gitConsts := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		if vs, ok := n.(*ast.ValueSpec); ok {
			for i, name := range vs.Names {
				if i < len(vs.Values) && isGitLiteral(vs.Values[i]) {
					gitConsts[name.Name] = true
				}
			}
		}
		return true
	})
	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != execName {
			return true
		}
		program := -1
		switch sel.Sel.Name {
		case "Command", "LookPath":
			program = 0
		case "CommandContext":
			program = 1
		}
		if program < 0 || len(call.Args) <= program {
			return true
		}
		arg := call.Args[program]
		if id, ok := arg.(*ast.Ident); (ok && gitConsts[id.Name]) || isGitLiteral(arg) {
			out = append(out, rel+":"+strconv.Itoa(fset.Position(call.Pos()).Line))
		}
		return true
	})
	return out
}

func isGitLiteral(e ast.Expr) bool {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}
	s, err := strconv.Unquote(lit.Value)
	return err == nil && s == "git"
}

// TestGuardFindsDirectCalls keeps the guard honest: it must flag each form it
// claims to catch.
func TestGuardFindsDirectCalls(t *testing.T) {
	dir := t.TempDir()
	src := `package p

import (
	osexec "os/exec"
	"context"
)

const program = "git"

func a() { _ = osexec.Command("git", "status") }
func b(ctx context.Context) { _ = osexec.CommandContext(ctx, "git") }
func c() { _, _ = osexec.LookPath("git") }
func d() { _ = osexec.Command(program) }
func e() { _ = osexec.Command("go", "version") }
`
	path := filepath.Join(dir, "p.go")
	if err := writeFile(path, src); err != nil {
		t.Fatal(err)
	}
	got := directGitCalls(t, path, "p.go")
	want := []string{"p.go:10", "p.go:11", "p.go:12", "p.go:13"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("guard found %v, want %v", got, want)
	}
}

func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o600)
}
