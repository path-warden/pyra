package codegraph

import (
	"encoding/json"
	"flag"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/testkit"
)

var updateResolutionGolden = flag.Bool("update-resolution-golden", false, "rewrite internal/codegraph/testdata/resolution")

func buildTree(t *testing.T, files map[string]string) *Graph {
	t.Helper()
	root := t.TempDir()
	testkit.WriteTree(t, root, files)
	g, err := Build(codeintel.NewOps(nil, root), []string{root}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// edgeTable renders every labelled edge as "from -> to kind origin confidence".
func edgeTable(g *Graph) string {
	var b strings.Builder
	for _, id := range g.Order {
		for _, e := range g.Symbols[id].Edges {
			fmt.Fprintf(&b, "%s -> %s %s %s %.2f\n", id, e.To, e.Kind, e.Origin, e.Confidence)
		}
	}
	ids := make([]string, 0, len(g.External))
	for id := range g.External {
		ids = append(ids, id)
	}
	for _, id := range sortedStrings(ids) {
		fmt.Fprintf(&b, "external %s\n", id)
	}
	return b.String()
}

func sortedStrings(s []string) []string {
	out := append([]string(nil), s...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j-1] > out[j]; j-- {
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}

// edgeOf returns the labelled edge from the symbol named from (in file) to
// the symbol named to (in toFile).
func edgeOf(t *testing.T, g *Graph, fromFile, from, toFile, to string) Edge {
	t.Helper()
	for _, id := range g.Order {
		n := g.Symbols[id]
		if n.File != fromFile || n.Name != from {
			continue
		}
		for _, e := range n.Edges {
			if tn := g.Symbols[e.To]; tn != nil && tn.File == toFile && tn.Name == to {
				return e
			}
		}
	}
	t.Fatalf("no edge %s#%s -> %s#%s", fromFile, from, toFile, to)
	return Edge{}
}

// TestResolutionGolden pins the per-language edge table (kind, origin, and
// confidence of every edge) of the polyglot fixture (OKF-N3GWW3KZRC56
// Requirement 2).
func TestResolutionGolden(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"polyglot": testkit.PolyglotGraphFixture(),
		"newlangs": newLanguagesFixture(),
	} {
		t.Run(name, func(t *testing.T) {
			g := buildTree(t, files)
			compareCompatGoldenFlag(t, filepath.Join("testdata", "resolution", name+".edges"), edgeTable(g), *updateResolutionGolden)
		})
	}
}

// TestInclusionEdgesAreBashOnly: a Bash inclusion is a file edge even with no
// call into the sourced file, a script that sources itself gains no edge, and
// a C include still adds a file edge only through a reference, as before.
func TestInclusionEdgesAreBashOnly(t *testing.T) {
	g := buildTree(t, map[string]string{
		"a.c":     "#include \"b.h\"\nint main(void) { return 0; }\n",
		"b.h":     "int unused(void) { return 0; }\n",
		"s.sh":    "source ./t.sh\n",
		"t.sh":    "f() { :; }\n",
		"self.sh": "source ./self.sh\ng() { :; }\n",
	})
	for file, want := range map[string][]string{"a.c": nil, "s.sh": {"t.sh"}, "self.sh": nil} {
		if got := g.FileEdges[file]; strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("file edges of %s = %v, want %v", file, got, want)
		}
	}
}

// TestShellResolutionGolden pins the Bash graph (OKF-GRGF6NN9NVWE REQ-1201,
// design 3.11): which files are Bash, the symbol edges, and the file edges of
// `source` and `.` inclusions. A literal path resolves against the sourcing
// file's directory, then the repository root; the dynamic `source "$X"` and
// `. "$DIR/extra.sh"`, and a missing file, stay unresolved and add no edge
// and no external node. A call outside any function is not a reference.
func TestShellResolutionGolden(t *testing.T) {
	g := buildTree(t, shellFixture())
	var b strings.Builder
	b.WriteString("# files with symbols\n")
	files := make([]string, 0, len(g.Files))
	for f := range g.Files {
		files = append(files, f)
	}
	for _, f := range sortedStrings(files) {
		fmt.Fprintf(&b, "%s\n", f)
	}
	b.WriteString("# symbol edges\n")
	b.WriteString(edgeTable(g))
	b.WriteString("# file edges\n")
	from := make([]string, 0, len(g.FileEdges))
	for f := range g.FileEdges {
		from = append(from, f)
	}
	for _, f := range sortedStrings(from) {
		for _, to := range g.FileEdges[f] {
			fmt.Fprintf(&b, "%s -> %s\n", f, to)
		}
	}
	compareCompatGoldenFlag(t, filepath.Join("testdata", "resolution", "shell.edges"), b.String(), *updateResolutionGolden)
}

// shellFixture exercises Bash detection, functions, calls, and inclusions.
func shellFixture() map[string]string {
	return map[string]string{
		"scripts/lib.sh": "#!/bin/bash\nlog() { echo \"$1\"; }\ndie() { log \"fatal: $1\"; exit 1; }\n",
		"scripts/deploy.sh": "#!/bin/bash\n" +
			"source ./lib.sh\n" + // the sourcing file's directory
			". 'common/env.sh'\n" + // the repository root
			"source \"$X\"\n" + // dynamic
			". \"$DIR/extra.sh\"\n" + // dynamic
			"source missing.sh\n" + // no such file
			"deploy() { log \"deploying\"; die \"x\"; helper; }\n" +
			"helper() { :; }\n" +
			"deploy\n", // a top-level call is not a reference
		"common/env.sh":   "export ENV=prod\nfunction setup { :; }\n",
		"bin/release":     "#!/usr/bin/env bash\nsource scripts/lib.sh\nrelease() { log \"release\"; setup; }\n",
		"tools/gradlew":   "#!/bin/sh\nmain() { :; }\n",
		"tools/notes":     "release() { :; }\n",  // no extension, no shebang: not Bash
		"tools/.zshrc":    "zsh_only() { :; }\n", // gotreesitter calls it Bash; design 3.11 does not
		"tools/build.zsh": "zsh_build() { :; }\n",
		"tools/py":        "#!/usr/bin/env python3\ndef main():\n    pass\n",
		"tools/escape.sh": "source /etc/profile\nsource ../outside.sh\nescape() { :; }\n",
		// Only the first argument is the sourced file; a double-quoted literal
		// path resolves like a bare one.
		"scripts/args.sh":   "source ./lib.sh scripts/deploy.sh\n",
		"scripts/quoted.sh": "source \"lib.sh\"\n",
	}
}

// newLanguagesFixture exercises C, C++, and Kotlin: includes with
// header/implementation pairing, class hierarchies, typed locals and members,
// implicit receivers, and imports.
func newLanguagesFixture() map[string]string {
	return map[string]string{
		"include/util.h": "#ifndef UTIL_H\n#define UTIL_H\nint helper(int a);\ntypedef struct point { int x; } point_t;\n#endif\n",
		"src/util.c":     "#include \"util.h\"\nint helper(int a) { return a; }\n",
		"src/other.c":    "int helper(int a) { return a * 2; }\n",
		"src/main.c":     "#include \"../include/util.h\"\n#include <stdio.h>\n#define SQ(x) ((x)*(x))\nint main(void) { point_t p; helper(1); printf(\"x\"); return SQ(2); }\n",
		"cpp/server.hpp": "#pragma once\nnamespace net {\nclass Base { public: virtual void run() {} };\nclass Server : public Base {\n public:\n  void handle() { this->run(); }\n  void start(int n);\n  Store* store;\n};\n}\n",
		"cpp/store.hpp":  "class Store { public: void put() {} };\nclass Other { public: void put() {} void handle() {} };\n",
		"cpp/server.cpp": "#include \"server.hpp\"\n#include \"store.hpp\"\n#include <vector>\nvoid Server::start(int n) { Server s; s.handle(); auto p = new Server(); p->handle(); store->put(); }\n",
		"kt/src/main/kotlin/com/acme/core/Repo.kt":   "package com.acme.core\n\nclass Repo {\n    fun save() {}\n}\n",
		"kt/src/main/kotlin/com/acme/other/Cache.kt": "package com.acme.other\n\nclass Cache {\n    fun save() {}\n    fun get() {}\n}\n",
		"kt/src/main/kotlin/com/acme/app/App.kt":     "package com.acme.app\n\nimport com.acme.core.Repo\nimport kotlinx.coroutines.launch\n\nopen class Base\n\ninterface Named {\n    fun name(): String\n}\n\nclass App(private val repo: Repo) : Base(), Named {\n    override fun name(): String = \"app\"\n\n    fun run() {\n        val local = Repo()\n        local.save()\n        this.repo.save()\n        helper()\n        name()\n    }\n}\n\nfun helper() {}\n",
	}
}

// TestEdgesLabelEveryOutTarget: Edges begins with exactly one edge per Out
// target, in Out order; any further edges lead to external nodes (REQ-101,
// REQ-203).
func TestEdgesLabelEveryOutTarget(t *testing.T) {
	g := buildTree(t, testkit.PolyglotGraphFixture())
	for _, id := range g.Order {
		n := g.Symbols[id]
		if len(n.Edges) < len(n.Out) {
			t.Fatalf("%s: %d edges for %d Out targets", id, len(n.Edges), len(n.Out))
		}
		for i, to := range n.Out {
			if n.Edges[i].To != to {
				t.Fatalf("%s: edge %d = %s, want Out target %s", id, i, n.Edges[i].To, to)
			}
		}
		for _, e := range n.Edges[len(n.Out):] {
			if !g.IsExternal(e.To) || e.Kind != KindImports {
				t.Errorf("%s: extra edge %+v is not an imports edge to an external node", id, e)
			}
		}
		for _, e := range n.Edges {
			if e.Confidence != Confidence(e.Origin) {
				t.Errorf("%s: edge %+v confidence does not match its origin", id, e)
			}
			if kindRank[e.Kind] == 0 && e.Kind != KindCalls {
				t.Errorf("%s: edge %+v has an unknown kind", id, e)
			}
		}
	}
}

func TestOriginTable(t *testing.T) {
	prev := 1.0
	for _, o := range Origins {
		c := Confidence(o)
		if c <= 0 || c >= prev {
			t.Fatalf("origin %s confidence %.2f is not strictly below %.2f", o, c, prev)
		}
		prev = c
	}
	if !(ConfidenceNameAmbiguous < DefaultMinConfidence && DefaultMinConfidence < ConfidenceNameUnique) {
		t.Fatalf("default floor %.2f must exclude only name_ambiguous", DefaultMinConfidence)
	}
}

// TestResolutionOrigins covers each origin with a targeted fixture.
func TestResolutionOrigins(t *testing.T) {
	g := buildTree(t, map[string]string{
		// local_scope: a nested arrow shadows the top-level function.
		"js/scope.js": "export function outer() {\n  const inner = () => 1;\n  return inner();\n}\n\nexport function inner() {\n  return 2;\n}\n",
		// A parameter shadows every definition of its name.
		"py/shadow.py": "def helper():\n    return 1\n\n\ndef run(helper):\n    return helper()\n",
		"py/other.py":  "def helper():\n    return 2\n",
		// same_file / same_package / name_unique / name_ambiguous (Go).
		"g/a/a.go":    "package a\n\nfunc One() {}\n\nfunc Caller() { One(); Two(); Three(); Dup() }\n",
		"g/a/b.go":    "package a\n\nfunc One() {}\n\nfunc Two() {}\n",
		"g/c/c.go":    "package c\n\nfunc Three() {}\n\nfunc Dup() {}\n",
		"g/d/d.go":    "package d\n\nfunc Dup() {}\n",
		"g/e/e.go":    "package e\n\nfunc One() {}\n",
		"rs/lib.rs":   "pub struct App;\n\npub trait Named {}\n\nimpl Named for App {}\n\nimpl App {\n    pub fn run(&self) {}\n}\n",
		"rs/other.rs": "pub fn run() {}\n",
	})
	cases := []struct {
		fromFile, from, toFile, to, origin, kind string
	}{
		{"js/scope.js", "outer", "js/scope.js", "inner", OriginLocalScope, KindCalls},
		{"py/shadow.py", "run", "py/shadow.py", "helper", OriginNameAmbiguous, KindCalls},
		{"py/shadow.py", "run", "py/other.py", "helper", OriginNameAmbiguous, KindCalls},
		{"g/a/a.go", "Caller", "g/a/a.go", "One", OriginSameFile, KindCalls},
		{"g/a/a.go", "Caller", "g/a/b.go", "One", OriginNameAmbiguous, KindCalls},
		{"g/a/a.go", "Caller", "g/e/e.go", "One", OriginNameAmbiguous, KindCalls},
		{"g/a/a.go", "Caller", "g/a/b.go", "Two", OriginSamePackage, KindCalls},
		{"g/a/a.go", "Caller", "g/c/c.go", "Three", OriginNameUnique, KindCalls},
		{"g/a/a.go", "Caller", "g/c/c.go", "Dup", OriginNameAmbiguous, KindCalls},
		{"g/a/a.go", "Caller", "g/d/d.go", "Dup", OriginNameAmbiguous, KindCalls},
	}
	for _, c := range cases {
		e := edgeOf(t, g, c.fromFile, c.from, c.toFile, c.to)
		if e.Origin != c.origin || e.Kind != c.kind {
			t.Errorf("%s#%s -> %s#%s = %s/%s, want %s/%s", c.fromFile, c.from, c.toFile, c.to, e.Kind, e.Origin, c.kind, c.origin)
		}
	}
	// The polyglot fixture covers import_resolved and receiver_typed in every
	// pre-slice language; spot-check one of each.
	nl := buildTree(t, newLanguagesFixture())
	for _, c := range []struct{ fromFile, from, toFile, to, origin, kind string }{
		{"src/main.c", "main", "src/util.c", "helper", OriginImportResolved, KindCalls},
		{"src/main.c", "main", "src/other.c", "helper", OriginNameAmbiguous, KindCalls},
		{"src/main.c", "main", "include/util.h", "point_t", OriginImportResolved, KindTypeUse},
		{"src/main.c", "main", "src/main.c", "SQ", OriginSameFile, KindCalls},
		{"cpp/server.cpp", "start", "cpp/server.hpp", "handle", OriginReceiverTyped, KindCalls},
		{"cpp/server.cpp", "start", "cpp/store.hpp", "handle", OriginNameAmbiguous, KindCalls},
		{"cpp/server.cpp", "start", "cpp/store.hpp", "put", OriginReceiverTyped, KindCalls},
		{"cpp/server.hpp", "Server", "cpp/server.hpp", "Base", OriginSameFile, KindExtends},
		{"kt/src/main/kotlin/com/acme/app/App.kt", "App", "kt/src/main/kotlin/com/acme/app/App.kt", "Named", OriginSameFile, KindImplements},
		{"kt/src/main/kotlin/com/acme/app/App.kt", "App", "kt/src/main/kotlin/com/acme/app/App.kt", "Base", OriginSameFile, KindExtends},
		{"kt/src/main/kotlin/com/acme/app/App.kt", "run", "kt/src/main/kotlin/com/acme/core/Repo.kt", "Repo", OriginImportResolved, KindCalls},
		{"kt/src/main/kotlin/com/acme/app/App.kt", "run", "kt/src/main/kotlin/com/acme/core/Repo.kt", "save", OriginReceiverTyped, KindCalls},
		{"kt/src/main/kotlin/com/acme/app/App.kt", "run", "kt/src/main/kotlin/com/acme/other/Cache.kt", "save", OriginNameAmbiguous, KindCalls},
		{"kt/src/main/kotlin/com/acme/app/App.kt", "run", "kt/src/main/kotlin/com/acme/app/App.kt", "name", OriginReceiverTyped, KindCalls},
	} {
		if e := edgeOf(t, nl, c.fromFile, c.from, c.toFile, c.to); e.Origin != c.origin || e.Kind != c.kind {
			t.Errorf("%s#%s -> %s#%s = %s/%s, want %s/%s", c.fromFile, c.from, c.toFile, c.to, e.Kind, e.Origin, c.kind, c.origin)
		}
	}

	pg := buildTree(t, testkit.PolyglotGraphFixture())
	for _, c := range []struct{ fromFile, from, toFile, to, origin string }{
		{"app/app.go", "Run", "store/store.go", "New", OriginImportResolved},
		{"app/app.go", "Run", "store/store.go", "Get", OriginReceiverTyped},
		{"app/app.go", "Run", "cache/cache.go", "Get", OriginReceiverTyped},
		{"main.py", "run", "pkg/models.py", "User", OriginImportResolved},
		{"main.py", "run", "pkg/models.py", "save", OriginReceiverTyped},
		{"main.py", "run", "pkg/admin.py", "save", OriginNameAmbiguous},
		{"pkg/models.py", "save", "pkg/models.py", "validate", OriginReceiverTyped},
		{"src/main.ts", "main", "lib/math.ts", "add", OriginImportResolved},
		{"src/main.ts", "main", "lib/math.ts", "sum", OriginReceiverTyped},
		{"src/view.tsx", "View", "lib/math.ts", "add", OriginImportResolved},
		{"web/app.js", "render", "packages/util/src/index.js", "fmt", OriginImportResolved},
		{"web/app.js", "render", "web/legacy.js", "fmt", OriginNameAmbiguous},
		{"src/main/java/com/acme/app/App.java", "main", "src/main/java/com/acme/core/Repo.java", "Repo", OriginImportResolved},
		{"src/main/java/com/acme/app/App.java", "main", "src/main/java/com/acme/core/Repo.java", "save", OriginReceiverTyped},
		{"src/main/java/com/acme/app/App.java", "main", "src/main/java/com/acme/other/Cache.java", "save", OriginNameAmbiguous},
		{"src/lib.rs", "start", "src/util.rs", "handle", OriginReceiverTyped},
	} {
		if e := edgeOf(t, pg, c.fromFile, c.from, c.toFile, c.to); e.Origin != c.origin {
			t.Errorf("%s#%s -> %s#%s origin = %s, want %s", c.fromFile, c.from, c.toFile, c.to, e.Origin, c.origin)
		}
	}
}

// TestEdgeKinds classifies Rust impl references: a trait is implemented, an
// inherent impl only references its type.
func TestEdgeKinds(t *testing.T) {
	cases := map[[2]string]string{
		{"call", ""}:                   KindCalls,
		{"class", "type"}:              KindTypeUse,
		{"implementation", "trait"}:    KindImplements,
		{"implementation", "type"}:     KindReferences,
		{"extends", ""}:                KindExtends,
		{"implements", ""}:             KindImplements,
		{"include", ""}:                KindImports,
		{"something_else", "whatever"}: KindReferences,
	}
	for in, want := range cases {
		if got := edgeKind(in[0], in[1]); got != want {
			t.Errorf("edgeKind(%q, %q) = %s, want %s", in[0], in[1], got, want)
		}
	}
}

// TestResolverPanicFallsBackPerFile: a resolver failure in one file stamps
// that file's edges by name matching and leaves the build and other files
// intact (REQ-209).
func TestResolverPanicFallsBackPerFile(t *testing.T) {
	resolveFaultHook = func(file string) {
		if file == "app/app.go" {
			panic("injected resolver fault")
		}
	}
	defer func() { resolveFaultHook = nil }()
	g := buildTree(t, testkit.PolyglotGraphFixture())
	// Run → store.New has a unique name: name matching gives name_unique.
	if e := edgeOf(t, g, "app/app.go", "Run", "store/store.go", "New"); e.Origin != OriginNameUnique {
		t.Errorf("fallback edge origin = %s, want name_unique", e.Origin)
	}
	// Run → Get collides: name matching gives name_ambiguous.
	if e := edgeOf(t, g, "app/app.go", "Run", "store/store.go", "Get"); e.Origin != OriginNameAmbiguous {
		t.Errorf("fallback edge origin = %s, want name_ambiguous", e.Origin)
	}
	// Other files still resolve.
	if e := edgeOf(t, g, "main.py", "run", "pkg/models.py", "save"); e.Origin != OriginReceiverTyped {
		t.Errorf("unaffected file origin = %s, want receiver_typed", e.Origin)
	}
	found := false
	for _, d := range g.Diagnostics {
		if strings.Contains(d, "app/app.go") && strings.Contains(d, "injected resolver fault") {
			found = true
		}
	}
	if !found {
		t.Errorf("fallback not diagnosed: %v", g.Diagnostics)
	}
}

// TestExternalNodes: unresolvable non-relative imports become external nodes
// keyed by normalized package name, with imports edges (REQ-210), and stay
// out of every whole-graph analysis (REQ-301).
func TestExternalNodes(t *testing.T) {
	g := buildTree(t, map[string]string{
		"go.mod":   "module example.com/m\n\nrequire github.com/spf13/cobra v1.8.0\n",
		"main.go":  "package main\n\nimport (\n\t\"fmt\"\n\t\"github.com/spf13/cobra/doc\"\n)\n\nfunc main() { fmt.Println(); doc.GenMarkdown() }\n",
		"web/a.ts": "import { useState } from 'react';\nimport { x } from '@scope/pkg/deep/path';\n\nexport function f() { return useState(x); }\n",
		"py/a.py":  "import numpy.linalg as la\n\n\ndef f():\n    return la.norm()\n",
	})
	want := []string{
		"external:go:fmt", "external:go:github.com/spf13/cobra",
		"external:npm:@scope/pkg", "external:npm:react", "external:pypi:numpy",
	}
	for _, id := range want {
		if !g.IsExternal(id) {
			t.Errorf("missing external node %s (have %v)", id, g.External)
		}
	}
	main := g.Symbols[findByName(g, "main")[0].ID]
	hasFmt := false
	for _, e := range main.Edges {
		if e.To == "external:go:fmt" && e.Kind == KindImports && e.Origin == OriginImportResolved {
			hasFmt = true
		}
	}
	if !hasFmt {
		t.Errorf("main has no imports edge to external:go:fmt: %+v", main.Edges)
	}
	if got := g.FileImports["web/a.ts"]; len(got) != 2 {
		t.Errorf("web/a.ts file imports = %v", got)
	}
	// External nodes never enter the analyses.
	payload, _ := json.Marshal(map[string]any{"order": g.Order, "rank": g.PageRank(), "communities": g.Communities(), "cycles": g.Cycles(), "reach": g.Reachability()})
	if strings.Contains(string(payload), "external:") {
		t.Errorf("an external node leaked into an analysis: %s", payload)
	}
}

// TestGraphDeterministicEdges: identical state yields byte-identical edges,
// origins, and confidence, with no network access (REQ-703, REQ-704).
func TestGraphDeterministicEdges(t *testing.T) {
	testkit.WithNoNetwork(t)
	root := t.TempDir()
	testkit.WriteTree(t, root, testkit.PolyglotGraphFixture())
	testkit.AssertDeterministic(t, func() []byte {
		g, err := Build(codeintel.NewOps(nil, root), []string{root}, Options{})
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(map[string]any{"edges": edgeTable(g), "graph": g})
		return b
	})
}
