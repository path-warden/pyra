package changerisk

import (
	"slices"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// TestGradleLayoutIsBuiltIn (REQ-601), in a single-module build and a module
// of a multi-module one.
func TestGradleLayoutIsBuiltIn(t *testing.T) {
	for src, want := range map[string][]string{
		"src/main/java/com/acme/Store.java": {
			"src/test/java/com/acme/StoreTest.java", "src/test/java/com/acme/StoreTests.java", "src/test/java/com/acme/StoreIT.java"},
		"server/api/src/main/java/com/acme/Api.java": {
			"server/api/src/test/java/com/acme/ApiTest.java", "server/api/src/test/java/com/acme/ApiTests.java", "server/api/src/test/java/com/acme/ApiIT.java"},
		"app/src/main/kotlin/Main.kt": {
			"app/src/test/kotlin/MainTest.kt", "app/src/test/kotlin/MainTests.kt", "app/src/test/kotlin/MainIT.kt"},
	} {
		if !needsTest(src, nil) {
			t.Errorf("%s must need a test", src)
		}
		if got := testCandidates(src); !slices.Equal(got, want) {
			t.Errorf("%s: candidates = %v, want %v", src, got, want)
		}
	}
	for _, test := range []string{
		"src/test/java/com/acme/StoreTest.java", "src/test/java/com/acme/StoreIT.java", "x/src/test/kotlin/MainTests.kt",
	} {
		if needsTest(test, nil) {
			t.Errorf("%s is a test, and must not need one", test)
		}
	}
	// Outside a Gradle layout nothing changes: Java keeps its same-directory
	// convention, and Kotlin still needs no test (REQ-1601).
	if got := testCandidates("pkg/Foo.java"); !slices.Equal(got, []string{"pkg/FooTest.java"}) {
		t.Errorf("pkg/Foo.java: candidates = %v, want the same-directory convention", got)
	}
	if needsTest("pkg/Foo.kt", nil) {
		t.Error("Kotlin outside src/main/kotlin must not start needing tests")
	}
	// src/main/javascript is not src/main/java.
	if got := testCandidates("web/src/main/javascript/app.js"); slices.Contains(got, "web/src/test/java/app.js") || len(got) != 2 {
		t.Errorf("src/main/javascript matched the Java rule: %v", got)
	}
}

// TestConfiguredRulesComeFirst (REQ-602): a configured rule wins over the
// built-in one, and a configured extension makes its files need tests.
func TestConfiguredRulesComeFirst(t *testing.T) {
	rules, bad := compileRules([]config.TestMapping{
		{From: "sail/src", To: "sail/test/", Suffixes: []string{"_test"}, Ext: ".sail"},
		{From: "src/main/java/", To: "src/it/java/", Suffixes: []string{"Check"}, Ext: ".java"},
	})
	if len(bad) != 0 {
		t.Fatalf("valid rules rejected: %v", bad)
	}
	if !needsTest("mod/sail/src/forms/a.sail", rules) {
		t.Fatal("a configured extension must need a test")
	}
	if got := testCandidatesWith("mod/sail/src/forms/a.sail", rules); !slices.Equal(got, []string{"mod/sail/test/forms/a_test.sail"}) {
		t.Errorf("sail candidates = %v", got)
	}
	if needsTest("mod/sail/test/forms/a_test.sail", rules) {
		t.Error("a configured rule's test must not need a test")
	}
	if got := testCandidatesWith("src/main/java/X.java", rules); !slices.Equal(got, []string{"src/it/java/XCheck.java"}) {
		t.Errorf("the configured rule must win over the built-in one, got %v", got)
	}
	if needsTest("mod/sail/src/a.sail", nil) {
		t.Error("without the rule, .sail is not a language Pyra knows")
	}
}

// TestMalformedRulesAreReported (REQ-603).
func TestMalformedRulesAreReported(t *testing.T) {
	for want, m := range map[string]config.TestMapping{
		"from is empty":          {To: "t/", Suffixes: []string{"_t"}},
		"to is empty":            {From: "s/", Suffixes: []string{"_t"}},
		"has a .. segment":       {From: "s/../x", To: "t/", Suffixes: []string{"_t"}},
		"is absolute":            {From: "/abs", To: "t/", Suffixes: []string{"_t"}},
		"suffixes is empty":      {From: "s/", To: "t/"},
		"contains a path":        {From: "s/", To: "t/", Suffixes: []string{"../x"}},
		"must be empty or start": {From: "s/", To: "t/", Suffixes: []string{"_t"}, Ext: "sail"},
	} {
		rules, issues := compileRules([]config.TestMapping{{From: "ok/", To: "t/", Suffixes: []string{"_t"}}, m})
		if len(rules) != 1 || len(issues) != 1 {
			t.Errorf("%s: %d rules, %d issues; want the good rule kept and one issue", want, len(rules), len(issues))
			continue
		}
		iss := issues[0]
		if iss.Facts == nil || iss.Facts.Reason != "change_risk.test_mapping[1]" {
			t.Errorf("%s: facts = %+v, want the rule's name as the reason", want, iss.Facts)
		}
		if iss.Code != CodeInvalidTestMapping || iss.Severity != "error" || !strings.Contains(iss.Message, "change_risk.test_mapping[1]") || !strings.Contains(iss.Message, want) {
			t.Errorf("%s: issue %+v must be a blocking %s naming rule [1]", want, iss, CodeInvalidTestMapping)
		}
	}
}

// TestGradleFixtureNamesTheExistingTest (REQ-604): Store.java has a test in the
// tree, so the directive fires while the change leaves it out, names it, and
// stops once the change includes it.
func TestGradleFixtureNamesTheExistingTest(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatJavaGradleRepo(t)
	const src, test = "src/main/java/com/acme/store/Store.java", "src/test/java/com/acme/store/StoreTest.java"
	find := func() *Finding {
		rep, err := Assess(root, root, Change{Mode: ModeStaged}, nil, codeintel.NewOps(nil, root), Options{})
		if err != nil {
			t.Fatal(err)
		}
		for i, d := range rep.Directives {
			if d.Code == CodeMissingTests && d.File == src {
				return &rep.Directives[i]
			}
		}
		return nil
	}
	f := find()
	if f == nil || f.ExpectedTest != test {
		t.Fatalf("directive = %+v, want a missing-tests finding expecting %s", f, test)
	}
	testkit.OpenGitRepo(t, root).Stage(map[string]string{test: "package com.acme.store;\n\nclass StoreTest {\n    void delete() { new Store().delete(\"k\"); }\n}\n"})
	if f := find(); f != nil {
		t.Fatalf("the change now includes the test, but the directive still fires: %+v", f)
	}
}
