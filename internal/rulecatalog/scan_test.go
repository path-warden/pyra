package rulecatalog

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/chasedputnam/pyra/"

// findingTypes are the types whose Code field holds a rule code, by package
// path and type name.
var findingTypes = map[string]bool{
	"internal/canon/model.Issue":     true,
	"internal/types.ValidationIssue": true,
	"internal/changegate.Finding":    true,
	"internal/changerisk.Finding":    true,
}

type scanned struct {
	pkg     string            // module-relative path, such as internal/canon/validate
	imports map[string]string // local name → module-relative path, per file
	file    *ast.File
}

// emittedCodes finds every rule code that the packages cmd/pyra links can place
// on a finding: a string literal or constant in the Code field of a finding
// literal, or passed to a helper whose parameter flows into that field, through
// any number of helpers. It returns code → set of components.
func emittedCodes(t *testing.T) map[string]map[string]bool {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}\t{{.Dir}}\t{{join .GoFiles \" \"}}{{end}}", "./cmd/pyra")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Skipf("go list unavailable: %v", err)
	}
	fset := token.NewFileSet()
	var files []scanned
	consts := map[string]string{} // "pkg.Name" → value
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) != 3 || !strings.HasPrefix(parts[0], module) {
			continue
		}
		pkg := strings.TrimPrefix(parts[0], module)
		for _, name := range strings.Fields(parts[2]) {
			f, err := parser.ParseFile(fset, filepath.Join(parts[1], name), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			imports := map[string]string{}
			for _, imp := range f.Imports {
				p, _ := strconv.Unquote(imp.Path.Value)
				if !strings.HasPrefix(p, module) {
					continue
				}
				local := filepath.Base(p)
				if imp.Name != nil {
					local = imp.Name.Name
				}
				imports[local] = strings.TrimPrefix(p, module)
			}
			files = append(files, scanned{pkg: pkg, imports: imports, file: f})
			for _, decl := range f.Decls {
				gd, ok := decl.(*ast.GenDecl)
				if !ok || gd.Tok != token.CONST {
					continue
				}
				for _, spec := range gd.Specs {
					vs := spec.(*ast.ValueSpec)
					for i, n := range vs.Names {
						if i < len(vs.Values) {
							if s, ok := stringLit(vs.Values[i]); ok {
								consts[pkg+"."+n.Name] = s
							}
						}
					}
				}
			}
		}
	}
	value := func(sc scanned, e ast.Expr) (string, bool) {
		if s, ok := stringLit(e); ok {
			return s, true
		}
		switch x := e.(type) {
		case *ast.Ident:
			s, ok := consts[sc.pkg+"."+x.Name]
			return s, ok
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok {
				s, ok := consts[sc.imports[id.Name]+"."+x.Sel.Name]
				return s, ok
			}
		}
		return "", false
	}
	isFinding := func(sc scanned, typ ast.Expr) bool {
		switch x := typ.(type) {
		case *ast.Ident:
			return findingTypes[sc.pkg+"."+x.Name]
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok {
				return findingTypes[sc.imports[id.Name]+"."+x.Sel.Name]
			}
		}
		return false
	}

	codes := map[string]map[string]bool{}
	add := func(code, pkg string) {
		if codes[code] == nil {
			codes[code] = map[string]bool{}
		}
		codes[code][strings.TrimPrefix(pkg, "internal/")] = true
	}
	// helpers: "pkg.Func" → index of the parameter that becomes a Code.
	helpers := map[string]int{}
	for changed := true; changed; {
		changed = false
		for _, sc := range files {
			for _, decl := range sc.file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				params := paramIndex(fn)
				mark := func(name string) {
					if i, ok := params[name]; ok {
						key := sc.pkg + "." + fn.Name.Name
						if _, seen := helpers[key]; !seen {
							helpers[key] = i
							changed = true
						}
					}
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					switch x := n.(type) {
					case *ast.CompositeLit:
						if !isFinding(sc, x.Type) {
							return true
						}
						for _, el := range x.Elts {
							kv, ok := el.(*ast.KeyValueExpr)
							if k, isID := kv.Key.(*ast.Ident); !ok || !isID || k.Name != "Code" {
								continue
							}
							if s, ok := value(sc, kv.Value); ok {
								add(s, sc.pkg)
							} else if id, ok := kv.Value.(*ast.Ident); ok {
								mark(id.Name)
							}
						}
					case *ast.CallExpr:
						name := ""
						switch f := x.Fun.(type) {
						case *ast.Ident:
							name = sc.pkg + "." + f.Name
						case *ast.SelectorExpr:
							if id, ok := f.X.(*ast.Ident); ok {
								name = sc.imports[id.Name] + "." + f.Sel.Name
							}
						}
						if i, ok := helpers[name]; ok && i < len(x.Args) {
							if s, ok := value(sc, x.Args[i]); ok {
								add(s, sc.pkg)
							} else if id, ok := x.Args[i].(*ast.Ident); ok {
								mark(id.Name)
							}
						}
					}
					return true
				})
			}
		}
	}
	// A code can also reach a finding through values the scan above does not
	// follow, such as relate's resolver, which returns a code that the caller
	// passes on. So a package that builds findings also emits each named rule
	// code constant (Code… or rule…) that its code references at least once.
	findingPkgs := map[string]bool{}
	for code, pkgs := range codes {
		_ = code
		for p := range pkgs {
			findingPkgs["internal/"+p] = true
		}
	}
	refs := map[string]int{} // "pkg.Name" → identifier uses, declarations excluded
	for _, sc := range files {
		declared := map[*ast.Ident]bool{}
		ast.Inspect(sc.file, func(n ast.Node) bool {
			if vs, ok := n.(*ast.ValueSpec); ok {
				for _, id := range vs.Names {
					declared[id] = true
				}
			}
			return true
		})
		ast.Inspect(sc.file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if !declared[x] {
					refs[sc.pkg+"."+x.Name]++
				}
			case *ast.SelectorExpr:
				if id, ok := x.X.(*ast.Ident); ok {
					refs[sc.imports[id.Name]+"."+x.Sel.Name]++
				}
			}
			return true
		})
	}
	for key, val := range consts {
		pkg, name, _ := strings.Cut(key, ".")
		if !findingPkgs[pkg] || refs[key] == 0 {
			continue
		}
		if strings.HasPrefix(name, "Code") || strings.HasPrefix(name, "rule") {
			add(val, pkg)
		}
	}
	return codes
}

func paramIndex(fn *ast.FuncDecl) map[string]int {
	out := map[string]int{}
	i := 0
	for _, field := range fn.Type.Params.List {
		if len(field.Names) == 0 {
			i++
			continue
		}
		for _, n := range field.Names {
			out[n.Name] = i
			i++
		}
	}
	return out
}

func stringLit(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

func TestPrintEmittedCodes(t *testing.T) {
	if os.Getenv("PYRA_PRINT_CODES") == "" {
		t.Skip("set PYRA_PRINT_CODES=1 to list the codes the scanner finds")
	}
	codes := emittedCodes(t)
	var names []string
	for c := range codes {
		names = append(names, c)
	}
	sort.Strings(names)
	for _, c := range names {
		var comps []string
		for p := range codes[c] {
			comps = append(comps, p)
		}
		sort.Strings(comps)
		t.Logf("%s\t%s", c, strings.Join(comps, ","))
	}
}
