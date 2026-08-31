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
	blocked := []string{"/internal/indexing", "/internal/retrieval", "/internal/knowledge", "/internal/workspace", "/internal/provider", "/internal/providers", "/internal/telemetry", "/internal/auth", "/internal/server", "/internal/ui"}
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
