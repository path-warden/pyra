package codeintel

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// defaultLanguageSet is the set `make build` parses (OKF-N3GWW3KZRC56
// REQ-501). TSX has its own grammar and registry entry but is documented as
// part of TypeScript.
var defaultLanguageSet = []string{"bash", "c", "cpp", "go", "java", "javascript", "kotlin", "python", "rust", "tsx", "typescript"}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, here, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(here), "..", ".."))
}

// makefileGrammarTags returns the grammar_subset_<lang> languages named in the
// Makefile's CODEINTEL_TAGS, sorted, and whether the umbrella grammar_subset
// tag is present.
func makefileGrammarTags(t *testing.T) ([]string, bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)CODEINTEL_TAGS\s*:=\s*(.*?)\n[^\t\n][^\n]*:=`).FindSubmatch(b)
	if m == nil {
		t.Fatal("CODEINTEL_TAGS not found in Makefile")
	}
	var langs []string
	umbrella := false
	for _, tok := range strings.Fields(strings.ReplaceAll(string(m[1]), "\\", " ")) {
		switch {
		case tok == "grammar_subset":
			umbrella = true
		case strings.HasPrefix(tok, "grammar_subset_"):
			langs = append(langs, strings.TrimPrefix(tok, "grammar_subset_"))
		}
	}
	sort.Strings(langs)
	return langs, umbrella
}

func TestDefaultLanguageSet(t *testing.T) {
	if got := DefaultRegistry().SupportedLanguages(); !reflect.DeepEqual(got, defaultLanguageSet) {
		t.Fatalf("registry languages = %v, want the default set %v", got, defaultLanguageSet)
	}
	tags, _ := makefileGrammarTags(t)
	if !reflect.DeepEqual(tags, defaultLanguageSet) {
		t.Fatalf("`make build` grammar tags = %v, want the default set %v", tags, defaultLanguageSet)
	}
}

// TestRegistryMatchesBuildTags fails when a registered language has no
// grammar_subset tag in the Makefile, or the reverse (REQ-505).
func TestRegistryMatchesBuildTags(t *testing.T) {
	tags, umbrella := makefileGrammarTags(t)
	if !umbrella {
		t.Fatal("CODEINTEL_TAGS must include grammar_subset")
	}
	entries, err := registryFS.ReadDir("registry")
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	sort.Strings(dirs)
	var loaders []string
	for name := range grammarLoaders {
		loaders = append(loaders, name)
	}
	sort.Strings(loaders)
	if !reflect.DeepEqual(dirs, tags) {
		t.Errorf("registry directories %v != Makefile grammar tags %v", dirs, tags)
	}
	if !reflect.DeepEqual(loaders, tags) {
		t.Errorf("grammarLoaders %v != Makefile grammar tags %v", loaders, tags)
	}
}

// TestDefaultLanguagesFullCoverage: every default language reports the full
// coverage tier (REQ-502, REQ-504).
func TestDefaultLanguagesFullCoverage(t *testing.T) {
	for _, lang := range defaultLanguageSet {
		if tier := CoverageTier(lang); tier != TierFull {
			t.Errorf("%s coverage tier = %s, want full", lang, tier)
		}
	}
	if tier := CoverageTier("ruby"); tier != TierUnparsed {
		t.Errorf("ruby coverage tier = %s, want unparsed", tier)
	}
}
