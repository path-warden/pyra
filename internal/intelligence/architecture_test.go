package intelligence

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const modulePath = "github.com/chasedputnam/pyra"

// TestArchitectureBoundary keeps the intelligence plane one-way. It scans
// production source only so test fixtures and test-only adapters cannot weaken
// the production dependency rule.
func TestArchitectureBoundary(t *testing.T) {
	_, here, _, _ := runtime.Caller(0)
	root := filepath.Clean(filepath.Join(filepath.Dir(here), "..", ".."))
	var violations []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		if filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, parseErr := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if parseErr != nil {
			return parseErr
		}
		rel, _ := filepath.Rel(root, path)
		pkg := importPackage(rel)
		for _, spec := range f.Imports {
			imp := strings.Trim(spec.Path.Value, `"`)
			if forbiddenImport(rel, pkg, imp) {
				violations = append(violations, rel+" imports "+imp)
			}
		}
		if strings.HasPrefix(pkg, modulePath+"/internal/intelligence") {
			ast.Inspect(f, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if ok && lit.Kind == token.STRING {
					value := strings.Trim(lit.Value, `"`)
					normalized := filepath.ToSlash(value)
					if strings.Contains(normalized, "canon/") || strings.Contains(normalized, "/canon") {
						violations = append(violations, rel+" contains canon path "+value)
					}
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(violations) != 0 {
		t.Fatalf("intelligence architecture boundary violated:\n%s", strings.Join(violations, "\n"))
	}
}

func importPackage(rel string) string {
	dir := filepath.ToSlash(filepath.Dir(rel))
	if dir == "." {
		return modulePath
	}
	return modulePath + "/" + dir
}

func forbiddenImport(rel, pkg, imp string) bool {
	canon := modulePath + "/internal/canon"
	intelligence := modulePath + "/internal/intelligence"
	if strings.HasPrefix(pkg, intelligence) {
		// Only read-only public Canon/store interfaces may be introduced later;
		// projection and approval are explicitly authority-owned operations.
		for _, suffix := range []string{"/project", "/projection", "/approval", "/approve"} {
			if strings.HasPrefix(imp, canon+suffix) {
				return true
			}
		}
	}
	blocked := []string{"/internal/indexing", "/internal/retrieval", "/internal/knowledge", "/internal/workspace", "/internal/provider", "/internal/providers", "/internal/telemetry", "/internal/auth", "/internal/server", "/internal/ui", "/internal/intelengine", "/internal/contracts", "/internal/hookctx", "/internal/perf", "/internal/refactor", "/internal/triage", "/internal/patchcheck", "/internal/healthsession"}
	if filepath.ToSlash(rel) == "internal/cli/gate.go" {
		if strings.HasPrefix(imp, intelligence) {
			return true
		}
		for _, p := range blocked {
			if strings.Contains(imp, p) {
				return true
			}
		}
	}
	if strings.HasPrefix(pkg, canon) {
		if strings.HasPrefix(imp, intelligence) {
			return true
		}
		for _, p := range blocked {
			if strings.Contains(imp, p) {
				return true
			}
		}
	}
	return false
}

// TestArchitectureBoundaryBlocksHookContext proves the boundary rule rejects a
// Canon package importing the agent context hooks (OKF-6XT62SP2VB99 REQ-702).
func TestArchitectureBoundaryBlocksHookContext(t *testing.T) {
	canonPkg := modulePath + "/internal/canon/validate"
	if !forbiddenImport("internal/canon/validate/x.go", canonPkg, modulePath+"/internal/hookctx") {
		t.Fatal("internal/canon importing internal/hookctx must be forbidden")
	}
	if !forbiddenImport("internal/cli/gate.go", modulePath+"/internal/cli", modulePath+"/internal/hookctx") {
		t.Fatal("the gate command importing internal/hookctx must be forbidden")
	}
}

// TestArchitectureBoundaryBlocksSlice5 proves the boundary rule rejects Canon
// or the gate command importing the performance, refactoring, or triage
// packages (OKF-GZQ0FA2VP32F REQ-602, REQ-407).
func TestArchitectureBoundaryBlocksSlice5(t *testing.T) {
	for _, pkg := range []string{"/internal/perf", "/internal/refactor", "/internal/triage"} {
		if !forbiddenImport("internal/canon/gate/x.go", modulePath+"/internal/canon/gate", modulePath+pkg) {
			t.Errorf("internal/canon importing %s must be forbidden", pkg)
		}
		if !forbiddenImport("internal/cli/gate.go", modulePath+"/internal/cli", modulePath+pkg) {
			t.Errorf("the gate command importing %s must be forbidden", pkg)
		}
	}
}
