package codeintel

import (
	"strings"
	"testing"
)

// TestRegistryQueriesCompile fails when an optional query file (imports,
// locals, types) is present but does not compile: compileOptional would
// otherwise degrade it to nil silently, and coverage would read "full" while
// resolution quietly lost its inputs.
func TestRegistryQueriesCompile(t *testing.T) {
	reg := DefaultRegistry()
	eng := NewEngine(reg)
	for _, name := range reg.SupportedLanguages() {
		lang := reg.langs[name].resolve()
		cq, err := eng.compiled(lang)
		if err != nil {
			t.Errorf("%s: tags.scm does not compile: %v", name, err)
			continue
		}
		for _, q := range []struct {
			file string
			text string
			ok   bool
		}{
			{"imports.scm", lang.Imports, cq.imports != nil},
			{"locals.scm", lang.Locals, cq.locals != nil},
			{"types.scm", lang.Types, cq.types != nil},
		} {
			if strings.TrimSpace(q.text) != "" && !q.ok {
				t.Errorf("%s: %s is present but does not compile", name, q.file)
			}
		}
	}
}
