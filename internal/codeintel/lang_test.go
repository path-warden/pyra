package codeintel

import (
	"strings"
	"testing"
)

// TestAllLanguages_TagsCompileAndExtract guards against grammar/query version
// drift: every provisioned language's tags query must compile against its
// gotreesitter grammar and extract the expected definition.
func TestAllLanguages_TagsCompileAndExtract(t *testing.T) {
	cases := []struct {
		name    string
		file    string
		src     string
		defName string
		defKind string
	}{
		{"go", "a.go", "package p\nfunc Alpha() {}\n", "Alpha", "function"},
		{"python", "a.py", "def beta():\n    pass\n", "beta", "function"},
		{"javascript", "a.js", "function gamma() {}\n", "gamma", "function"},
		{"typescript", "a.ts", "function delta(): void {}\n", "delta", "function"},
		{"tsx", "a.tsx", "function epsilon() { return null; }\n", "epsilon", "function"},
		{"java", "A.java", "class Zeta {\n  void eta() {}\n}\n", "Zeta", "class"},
		{"rust", "a.rs", "fn theta() {}\n", "theta", "function"},
		{"c", "a.c", "int iota(void) { return 0; }\n", "iota", "function"},
		{"c-struct", "a.h", "struct kappa { int x; };\n", "kappa", "class"},
		{"cpp", "a.cpp", "class Lambda { public: void mu() {} };\n", "mu", "method"},
		{"cpp-header", "a.h", "namespace n { class Nu {}; }\n", "Nu", "class"},
		{"kotlin", "a.kt", "class Xi {\n    fun omicron() {}\n}\n", "omicron", "method"},
		{"kotlin-fun", "b.kt", "fun pi() {}\n", "pi", "function"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, file := writeFixture(t, tc.file, tc.src)
			o := NewOps(nil, dir)
			syms, _, err := o.eng.Extract(file, tc.file)
			if err != nil {
				t.Fatalf("extract: %v", err)
			}
			found := false
			for _, s := range syms {
				if s.IsDefinition && s.Name == tc.defName {
					found = true
					if s.Kind != tc.defKind {
						t.Errorf("%s: kind = %q, want %q", tc.defName, s.Kind, tc.defKind)
					}
				}
			}
			if !found {
				t.Errorf("did not extract definition %q from %s (got %+v)", tc.defName, tc.name, syms)
			}
		})
	}
}

// TestPython_LocalsAndImportsCompile ensures the optional queries either compile
// (become usable) or degrade to nil without error — never break extraction.
func TestPython_LocalsAndImportsCompile(t *testing.T) {
	lang, err := DefaultRegistry().ForFile("x.py")
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(nil)
	cq, err := eng.compiled(lang)
	if err != nil {
		t.Fatalf("tags must compile: %v", err)
	}
	_ = cq.locals  // may be nil (graceful)
	_ = cq.imports // may be nil (graceful)
}

// TestNewLanguages_ReferencesAndParents covers reference extraction, parents,
// and receivers for the languages added by OKF-N3GWW3KZRC56 (REQ-503).
func TestNewLanguages_ReferencesAndParents(t *testing.T) {
	cases := []struct {
		file, src string
		// def → parent, and "recv.name" / "name" references
		parents map[string]string
		refs    []string
	}{
		{"a.c", "#include \"u.h\"\nint helper(int a) { return a; }\nint main(void) { point_t p; helper(1); obj->fn(2); return 0; }\n",
			map[string]string{"helper": "", "main": ""}, []string{"point_t", "helper", "obj->fn"}},
		{"a.cpp", "class Base { public: virtual void run() {} };\nclass Server : public Base {\n public:\n  void handle() { this->run(); }\n};\nvoid Server::start() { Server s; s.handle(); util::helper(); }\n",
			map[string]string{"run": "Base", "handle": "Server", "start": "", "Server": ""}, []string{"Base", "this->run", "Server", "s.handle", "util::helper"}},
		{"a.kt", "class App(private val repo: Repo) : Base(), Named {\n    fun run() {\n        val local = Repo()\n        local.save()\n        this.repo.save()\n        helper()\n    }\n}\n",
			map[string]string{"App": "", "run": "App"}, []string{"Repo", "Base", "Named", "Repo", "local.save", "this.repo.save", "helper"}},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			dir, file := writeFixture(t, tc.file, tc.src)
			syms, _, err := NewOps(nil, dir).eng.Extract(file, tc.file)
			if err != nil {
				t.Fatal(err)
			}
			parents := map[string]string{}
			var refs []string
			for _, s := range syms {
				if s.IsDefinition {
					p := ""
					if s.Parent != nil {
						p = *s.Parent
					}
					parents[s.Name] = p
					continue
				}
				r := s.Name
				if s.recv != "" {
					sep := "."
					switch {
					case strings.Contains(tc.src, s.recv+"->"+s.Name):
						sep = "->"
					case strings.Contains(tc.src, s.recv+"::"+s.Name):
						sep = "::"
					}
					r = s.recv + sep + s.Name
				}
				refs = append(refs, r)
			}
			for name, want := range tc.parents {
				if got, ok := parents[name]; !ok || got != want {
					t.Errorf("def %s parent = %q (found %v), want %q", name, got, ok, want)
				}
			}
			have := map[string]bool{}
			for _, r := range refs {
				have[r] = true
			}
			for _, want := range tc.refs {
				if !have[want] {
					t.Errorf("missing reference %q in %v", want, refs)
				}
			}
		})
	}
}
