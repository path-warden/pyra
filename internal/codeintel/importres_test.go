package codeintel

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// resolveAll resolves every import of file and renders "name=target" lines.
func resolveAll(t *testing.T, root, file string) []string {
	t.Helper()
	facts, err := NewOps(nil, root).Facts("")
	if err != nil {
		t.Fatal(err)
	}
	r := NewImportResolver(root, facts)
	for i := range facts {
		if facts[i].File != file {
			continue
		}
		var out []string
		for _, im := range facts[i].Imports {
			tgt := r.Resolve(&facts[i], im)
			name := im.Name
			if im.Kind == ImportWildcard {
				name = "*" + im.Module
			}
			s := name + "=" + tgt.String()
			if tgt.Namespace {
				s += " (namespace)"
			}
			out = append(out, s)
		}
		return out
	}
	t.Fatalf("no facts for %s", file)
	return nil
}

func assertLines(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved imports:\n got  %q\n want %q", got, want)
	}
}

func TestImportStrategy_TSConfigPaths(t *testing.T) {
	root := writeTree(t, map[string]string{
		"tsconfig.base.json": `{"compilerOptions": {"baseUrl": ".", "paths": {"@lib/*": ["lib/*"], "@core": ["core/index.ts"]}}}`,
		"app/tsconfig.json":  "{\n  // inherits aliases\n  \"extends\": \"../tsconfig.base\",\n}\n",
		"lib/math.ts":        "export function add() { return 1; }\n",
		"core/index.ts":      "export function boot() {}\n",
		"shared/util.ts":     "export function util() {}\n",
		"app/main.ts":        "import { add } from '@lib/math';\nimport { boot } from '@core';\nimport { util } from 'shared/util';\nexport function main() { add(); boot(); util(); }\n",
	})
	assertLines(t, resolveAll(t, root, "app/main.ts"),
		"add=[lib/math.ts]", "boot=[core/index.ts]", "util=[shared/util.ts]")
}

func TestImportStrategy_PackageWorkspaces(t *testing.T) {
	root := writeTree(t, map[string]string{
		"package.json":             `{"workspaces": {"packages": ["packages/*"]}}`,
		"pnpm-workspace.yaml":      "packages:\n  - tools/*\n",
		"packages/ui/package.json": `{"name": "@acme/ui", "main": "dist/index.js", "source": "src/index.ts"}`,
		"packages/ui/src/index.ts": "export function Button() {}\n",
		"packages/ui/src/theme.ts": "export function theme() {}\n",
		"tools/cli/package.json":   `{"name": "acme-cli"}`,
		"tools/cli/index.js":       "export function run() {}\n",
		"app/main.ts":              "import { Button } from '@acme/ui';\nimport { theme } from '@acme/ui/theme';\nimport { run } from 'acme-cli';\nexport function main() { Button(); theme(); run(); }\n",
	})
	assertLines(t, resolveAll(t, root, "app/main.ts"),
		"Button=[packages/ui/src/index.ts]", "theme=[packages/ui/src/theme.ts]", "run=[tools/cli/index.js]")
}

func TestImportStrategy_GoModule(t *testing.T) {
	root := writeTree(t, map[string]string{
		"go.mod":              "module example.com/m\n\ngo 1.22\n\nrequire (\n\tgithub.com/spf13/cobra v1.8.0 // indirect\n)\n",
		"store/store.go":      "package store\n\nfunc New() {}\n",
		"store/store_test.go": "package store\n\nfunc helper() {}\n",
		"app/app.go":          "package app\n\nimport (\n\tst \"example.com/m/store\"\n\t\"github.com/spf13/cobra/doc\"\n\t\"net/http\"\n)\n\nfunc Run() { st.New(); doc.X(); http.Get() }\n",
	})
	assertLines(t, resolveAll(t, root, "app/app.go"),
		"st=[store/store.go]", "doc=external:go:github.com/spf13/cobra", "http=external:go:net/http")
}

func TestImportStrategy_JSBarrelChain(t *testing.T) {
	root := writeTree(t, map[string]string{
		"lib/index.ts":         "export * from './level1';\n",
		"lib/level1.ts":        "export { deep } from './nested/level2';\n",
		"lib/nested/level2.ts": "export { impl as deep } from './level3';\n",
		"lib/nested/level3.ts": "export function impl() {}\n",
		"app.ts":               "import { deep } from './lib';\nexport function main() { deep(); }\n",
	})
	// deep → index (export *) → level1 → level2 (renamed) → level3 defines impl.
	assertLines(t, resolveAll(t, root, "app.ts"), "deep=[lib/nested/level3.ts]")
}

func TestImportStrategy_PyInitReexport(t *testing.T) {
	root := writeTree(t, map[string]string{
		"pkg/__init__.py": "from .models import User\nfrom . import helpers\n",
		"pkg/models.py":   "class User:\n    pass\n",
		"pkg/helpers.py":  "def h():\n    pass\n",
		"main.py":         "from pkg import User\nfrom pkg import helpers\nimport requests\n\n\ndef run():\n    return User(), helpers.h()\n",
	})
	assertLines(t, resolveAll(t, root, "main.py"),
		"User=[pkg/models.py]", "helpers=[pkg/helpers.py] (namespace)", "requests=external:pypi:requests")
}

func TestImportStrategy_JVMPackageDir(t *testing.T) {
	root := writeTree(t, map[string]string{
		"src/main/java/com/acme/core/Repo.java": "package com.acme.core;\npublic class Repo {}\n",
		"src/main/java/com/acme/core/Util.java": "package com.acme.core;\npublic class Util { public static void helper() {} }\n",
		"src/main/java/com/acme/app/App.java":   "package com.acme.app;\nimport com.acme.core.Repo;\nimport com.acme.core.*;\nimport static com.acme.core.Util.helper;\nimport java.util.List;\npublic class App {}\n",
	})
	assertLines(t, resolveAll(t, root, "src/main/java/com/acme/app/App.java"),
		"Repo=[src/main/java/com/acme/core/Repo.java src/main/java/com/acme/core/Util.java]",
		"*com.acme.core=[src/main/java/com/acme/core/Repo.java src/main/java/com/acme/core/Util.java]",
		"helper=[src/main/java/com/acme/core/Util.java]",
		"List=external:maven:java.util")
}

func TestImportStrategy_RustModule(t *testing.T) {
	root := writeTree(t, map[string]string{
		"Cargo.toml":     "[package]\nname = \"m\"\n",
		"src/lib.rs":     "mod net;\nuse crate::net::Server;\nuse serde::Deserialize;\npub fn f() {}\n",
		"src/net/mod.rs": "pub struct Server;\n",
	})
	assertLines(t, resolveAll(t, root, "src/lib.rs"),
		"net=[src/net/mod.rs]", "Server=[src/net/mod.rs]", "Deserialize=external:cargo:serde")
}

func TestManifestDiagnostics(t *testing.T) {
	root := writeTree(t, map[string]string{
		"tsconfig.json":               "{ not json",
		"package.json":                `{"workspaces": 42}`,
		"go.mod":                      "go 1.22\n",
		"build/compile_commands.json": "[{]",
	})
	d := strings.Join(ManifestDiagnostics(root), "\n")
	for _, want := range []string{"tsconfig_paths", "package_workspaces", "go_module", "c_include: build/compile_commands.json"} {
		if !strings.Contains(d, want) {
			t.Errorf("diagnostics missing %q:\n%s", want, d)
		}
	}
}

func TestCompileDatabaseIncludeDirs(t *testing.T) {
	root := writeTree(t, map[string]string{
		"include/a.h":                  "",
		"third/b.h":                    "",
		"quote/c.h":                    "",
		"sys/d.h":                      "",
		"broken/compile_commands.json": "not json",
	})
	outside := t.TempDir()
	db := fmt.Sprintf(`[
  {"directory": %q, "arguments": ["cc", "-I../include", "-iquote", "../quote", "-isystem%s/sys", "-I", %q, "-c", "x.c"]},
  {"directory": ".", "command": "cc -I ../third -I\"../include\" -c y.c"}
]`, filepath.Join(root, "build"), root, outside)
	if err := os.MkdirAll(filepath.Join(root, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "build", "compile_commands.json"), []byte(db), 0o644); err != nil {
		t.Fatal(err)
	}
	var diags []string
	got := compileDatabaseIncludeDirs(root, func(err error) { diags = append(diags, err.Error()) })
	// In-repository only, relative dirs against `directory`, first-seen order.
	want := []string{"include", "quote", "sys", "third"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("include dirs = %v, want %v", got, want)
	}
	if len(diags) != 1 || !strings.Contains(diags[0], "broken/compile_commands.json") {
		t.Errorf("diagnostics = %v, want one for the malformed database", diags)
	}
}

// TestImportStrategy_CInclude covers quoted includes (including file's
// directory, compile-database directories, repository root), angle-bracket
// includes (compile-database directories only), header/implementation
// pairing, and external headers (REQ-407–REQ-409).
func TestImportStrategy_CInclude(t *testing.T) {
	files := map[string]string{
		"src/local.h":                 "int local_fn(void);\n",
		"src/local.c":                 "#include \"local.h\"\nint local_fn(void) { return 0; }\n",
		"include/api/api.h":           "int api_fn(void);\n",
		"lib/api.c":                   "int api_fn(void) { return 1; }\n",
		"quoted/q.h":                  "int q_fn(void);\n",
		"sysinc/sys.h":                "int sys_fn(void);\n",
		"top.h":                       "int top_fn(void);\n",
		"outside_only.h":              "",
		"src/main.c":                  "#include \"local.h\"\n#include \"api/api.h\"\n#include \"q.h\"\n#include <sys.h>\n#include \"top.h\"\n#include <stdio.h>\n#include <ext.h>\nint main(void) { return local_fn() + api_fn(); }\n",
		"build/compile_commands.json": "",
	}
	root := writeTree(t, files)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "ext.h"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	db := fmt.Sprintf(`[{"directory": %q, "arguments": ["cc", "-I../include", "-iquote", "../quoted", "-isystem", "../sysinc", "-I%s", "-c", "../src/main.c"]}]`,
		filepath.Join(root, "build"), outside)
	if err := os.WriteFile(filepath.Join(root, "build", "compile_commands.json"), []byte(db), 0o644); err != nil {
		t.Fatal(err)
	}
	assertLines(t, resolveAll(t, root, "src/main.c"),
		"*local.h=[src/local.c src/local.h]",
		"*api/api.h=[include/api/api.h lib/api.c]",
		"*q.h=[quoted/q.h]",
		"*sys.h=[sysinc/sys.h]",
		"*top.h=[top.h]",
		"*stdio.h=external:c:stdio.h",
		"*ext.h=external:c:ext.h") // found only through an out-of-repository -I

	// A malformed compile database falls back to directory- and
	// root-relative resolution, with a diagnostic.
	if err := os.WriteFile(filepath.Join(root, "build", "compile_commands.json"), []byte("[{"), 0o644); err != nil {
		t.Fatal(err)
	}
	assertLines(t, resolveAll(t, root, "src/main.c"),
		"*local.h=[src/local.c src/local.h]",
		"*api/api.h=external:c:api/api.h",
		"*q.h=external:c:q.h",
		"*sys.h=external:c:sys.h",
		"*top.h=[top.h]",
		"*stdio.h=external:c:stdio.h",
		"*ext.h=external:c:ext.h")
	if d := strings.Join(ManifestDiagnostics(root), "\n"); !strings.Contains(d, "c_include: build/compile_commands.json") {
		t.Errorf("malformed compile database not diagnosed: %s", d)
	}
}

func TestImportStrategy_KotlinJVMPackageDir(t *testing.T) {
	root := writeTree(t, map[string]string{
		"src/main/kotlin/com/acme/core/Repo.kt":    "package com.acme.core\n\nclass Repo\n",
		"src/main/java/com/acme/util/Strings.java": "package com.acme.util;\npublic class Strings {}\n",
		"src/main/kotlin/com/acme/app/App.kt":      "package com.acme.app\n\nimport com.acme.core.Repo\nimport com.acme.util.*\nimport com.acme.core.Repo as R\nimport kotlinx.coroutines.launch\n\nclass App\n",
	})
	assertLines(t, resolveAll(t, root, "src/main/kotlin/com/acme/app/App.kt"),
		"Repo=[src/main/kotlin/com/acme/core/Repo.kt]",
		"*com.acme.util=[src/main/java/com/acme/util/Strings.java]",
		"R=[src/main/kotlin/com/acme/core/Repo.kt]",
		"launch=external:maven:kotlinx.coroutines")
}
