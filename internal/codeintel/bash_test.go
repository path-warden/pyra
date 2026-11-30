package codeintel

import (
	"os"
	"path/filepath"
	"testing"
)

// TestBashDetection (OKF-GRGF6NN9NVWE REQ-1201, design 3.11): a file is Bash
// when its extension is .sh or .bash, or when it has no extension and its
// first line runs /bin/sh, /bin/bash, or `/usr/bin/env bash`. Nothing else
// is, though gotreesitter maps more names to Bash.
func TestBashDetection(t *testing.T) {
	reg := DefaultRegistry()
	for _, c := range []struct {
		path, src string
		bash      bool
	}{
		{"a.sh", "", true},
		{"a.SH", "", true},
		{"a.bash", "", true},
		{"run", "#!/bin/sh\n", true},
		{"run", "#!/bin/bash -euo pipefail\r\nx\n", true},
		{"run", "#! /bin/bash\n", true},
		{"run", "#!/usr/bin/env bash\n", true},
		{"run", "#!/usr/bin/env python3\n", false},
		{"run", "#!/bin/zsh\n", false},
		{"run", "#!/usr/bin/env sh\n", false},
		{"run", "echo hi\n", false},
		{"run", "", false},
		{"run.txt", "#!/bin/bash\n", false},
		{"gradlew", "", false},
		{".zshrc", "#!/bin/bash\n", false},
		{"a.zsh", "", false},
		{"a.ksh", "", false},
		{"profile", "", false},
	} {
		var src []byte
		if c.src != "" {
			src = []byte(c.src)
		}
		lang, err := reg.ForSource(c.path, src)
		got := err == nil && lang.Name == "bash"
		if got != c.bash {
			t.Errorf("ForSource(%q, %q): bash = %v, want %v (err %v)", c.path, c.src, got, c.bash, err)
		}
	}
}

// TestBashOnDisk: an extensionless script is parsed through its shebang, and
// LanguageOfFile reads that first line too; a file it cannot read is judged
// by its name.
func TestBashOnDisk(t *testing.T) {
	root := writeTree(t, map[string]string{
		"bin/release": "#!/usr/bin/env bash\nrelease() { :; }\n",
		"bin/notes":   "release() { :; }\n",
	})
	reg := DefaultRegistry()
	for _, c := range []struct {
		rel    string
		lang   string
		parsed bool
	}{
		{"bin/release", "bash", true},
		{"bin/notes", "", false},
		{"bin/missing", "", false},
		{"bin/missing.sh", "bash", true},
	} {
		lang, parsed := reg.LanguageOfFile(filepath.Join(root, c.rel))
		if lang != c.lang || parsed != c.parsed {
			t.Errorf("LanguageOfFile(%s) = %q, %v; want %q, %v", c.rel, lang, parsed, c.lang, c.parsed)
		}
	}
	syms, _, err := NewEngine(nil).Extract(filepath.Join(root, "bin", "release"), "bin/release")
	if err != nil {
		t.Fatal(err)
	}
	var defs []Symbol
	for _, s := range syms {
		if s.IsDefinition {
			defs = append(defs, s)
		}
	}
	if len(defs) != 1 || defs[0].Name != "release" || defs[0].Kind != "function" || defs[0].ID != "bash:bin/release#release@2" {
		t.Errorf("definitions of bin/release = %+v", defs)
	}
	if _, _, err := NewEngine(nil).Extract(filepath.Join(root, "bin", "notes"), "bin/notes"); err == nil {
		t.Error("an extensionless file without a shebang was parsed")
	}
}

// TestBashSymbolsAndImports: both function forms are definitions, a command
// is a call reference, and only `source` or `.` with a literal first
// argument is an inclusion.
func TestBashSymbolsAndImports(t *testing.T) {
	root := writeTree(t, map[string]string{
		"lib.sh":   "log() { echo \"$1\"; }\n",
		"other.sh": "x() { :; }\n",
		// An absolute path names a file outside the repository, never this one.
		"etc/profile": "p() { :; }\n",
		"main.sh": "source ./lib.sh other.sh\n. 'other.sh'\nsource \"lib.sh\"\nsource \"$X\"\n. \"$D/x.sh\"\nsource $D/y.sh\nsource `pwd`/z.sh\nsource /etc/profile\n" +
			"main() { log hi; source lib.sh; }\nfunction second { main; }\n",
	})
	syms, _, err := NewEngine(nil).Extract(filepath.Join(root, "main.sh"), "main.sh")
	if err != nil {
		t.Fatal(err)
	}
	var defs, refs []string
	for _, s := range syms {
		if s.IsDefinition {
			defs = append(defs, s.Name+":"+s.Kind)
		} else {
			refs = append(refs, s.Name)
		}
	}
	if want := []string{"main:function", "second:function"}; !equalStrings(defs, want) {
		t.Errorf("definitions %v, want %v", defs, want)
	}
	for _, r := range refs {
		if r == "source" || r == "." {
			t.Errorf("%q is a call reference; it is an inclusion", r)
		}
	}
	assertLines(t, resolveAll(t, root, "main.sh"),
		"*./lib.sh=[lib.sh]",
		"*other.sh=[other.sh]",
		"*lib.sh=[lib.sh]",
		"*/etc/profile=[]",
		"*lib.sh=[lib.sh]",
	)
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestBashMetrics: Bash is a full-coverage language, with complexity counted
// from its branches and its && and || operators.
func TestBashMetrics(t *testing.T) {
	if tier := CoverageTier("bash"); tier != TierFull {
		t.Fatalf("bash tier = %s, want full", tier)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "m.sh")
	src := "f() {\n  if [ -n \"$1\" ] && [ -z \"$2\" ]; then\n    for x in a b; do echo $x; done\n  elif true; then\n    case $1 in a) echo a;; b) echo b;; esac\n  fi\n}\n"
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := NewEngine(nil).ExtractFacts(p, "m.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !f.Metrics.Supported || len(f.Metrics.Funcs) != 1 {
		t.Fatalf("metrics %+v", f.Metrics)
	}
	m := f.Metrics.Funcs[0]
	// 1 + if + elif + for + two case items + one &&.
	if m.Name != "f" || m.Cyclomatic != 7 || m.BoolOps != 1 || m.MaxNesting < 2 {
		t.Errorf("metrics of f = %+v", m)
	}
}
