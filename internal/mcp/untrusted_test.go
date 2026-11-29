package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/testkit"
)

// relatedCanon is a store with two related decisions and a Reference guide.
func relatedCanon(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, root, "canon/adr-001.md", "---\nschema_version: 1\nid: OKF-0000000000AA\ntype: decision\n---\n\n# Cache One\n\n## Status\n\nAccepted\n\n## Context\n\nThe cache in go:store/store.go#Put@7 grows.\n\n## Decision\n\nWe SHALL cache documents.\n\n## Consequences\n\nx\n\n## Related Decisions\n\n- adr-002\n")
	writeFile(t, root, "canon/adr-002.md", "---\nschema_version: 1\nid: OKF-1111111111BB\ntype: decision\n---\n\n# Cache Two\n\n## Status\n\nAccepted\n\n## Context\n\ncache\n\n## Decision\n\nd\n\n## Consequences\n\nx\n")
	writeFile(t, root, "guides/cache.md", "---\ntype: Guide\ntitle: Cache Guide\n---\n\n# Cache Guide\n\nHow document caching works.\n")
	return root
}

func untrustedServer(t *testing.T, root string, on bool) *Server {
	t.Helper()
	s, err := NewServer(ServerOptions{BundleDir: root, MaxResultChars: 1 << 20, UntrustedCanon: on})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// trustOf walks a decoded result and records, under the path to each object
// that has an "id", the object's trust label.
func trustOf(v any, at string, out map[string][]any) {
	switch x := v.(type) {
	case map[string]any:
		if _, ok := x["id"]; ok {
			out[at] = append(out[at], x["trust"])
		}
		for k, e := range x {
			trustOf(e, at+"."+k, out)
		}
	case []any:
		for _, e := range x {
			trustOf(e, at+"[]", out)
		}
	}
}

// canonCalls are the Canon tools and the paths of the Canon entries each
// returns. The pack's items are checked by tier in the test.
var canonCalls = []struct {
	tool    string
	args    map[string]any
	entries []string
}{
	{"get_artifact", map[string]any{"id": "OKF-0000000000AA"}, []string{""}},
	{"find_decisions", map[string]any{"topic": "cache"}, []string{".decisions[]"}},
	{"get_related", map[string]any{"id": "OKF-1111111111BB"}, []string{".incoming.items[]", ".neighborhood.nodes[]"}},
	{"code_for_artifact", map[string]any{"id": "OKF-0000000000AA"}, []string{".artifact"}},
	{"artifacts_for_symbol", map[string]any{"id": "go:store/store.go#Put@7"}, []string{".artifacts[]"}},
	{"get_context", map[string]any{"query": "cache", "token_budget": float64(4000)}, nil},
}

// TestUntrustedCanonLabelsEveryCanonEntry (OKF-GRGF6NN9NVWE REQ-1103): with
// --untrusted-canon, every Canon entry a Canon tool returns carries trust
// "repository" and nothing else does, a Reference item in the pack is not
// labeled, and the pack begins with the fixed notice.
func TestUntrustedCanonLabelsEveryCanonEntry(t *testing.T) {
	s := untrustedServer(t, relatedCanon(t), true)
	for _, c := range canonCalls {
		if c.entries == nil {
			continue
		}
		t.Run(c.tool, func(t *testing.T) {
			text := callCompatTool(t, s, c.tool, c.args)
			var v any
			if err := json.Unmarshal([]byte(text), &v); err != nil {
				t.Fatal(err)
			}
			labels := map[string][]any{}
			trustOf(v, "", labels)
			canon := map[string]bool{}
			for _, at := range c.entries {
				canon[at] = true
				if len(labels[at]) == 0 {
					t.Fatalf("no Canon entry at %q in %s", at, text)
				}
			}
			for at, trusts := range labels {
				for _, trust := range trusts {
					if want := canon[at]; want != (trust == trustRepository) || !want && trust != nil {
						t.Errorf("object at %q has trust %v; Canon entry: %v\n%s", at, trust, want, text)
					}
				}
			}
		})
	}

	text := callCompatTool(t, s, "get_context", map[string]any{"query": "cache", "token_budget": float64(4000)})
	if !strings.HasPrefix(text, "{\n  \"notice\": "+jsonQuote(UntrustedCanonNotice)+",\n") {
		t.Errorf("the pack does not begin with the notice:\n%s", text)
	}
	var pack struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(text), &pack); err != nil {
		t.Fatal(err)
	}
	tiers := map[string]bool{}
	for _, it := range pack.Items {
		tiers[it["tier"].(string)] = true
		if canon := it["tier"] == "canon"; canon != (it["trust"] == trustRepository) {
			t.Errorf("pack item %v (tier %v) has trust %v", it["id"], it["tier"], it["trust"])
		}
	}
	if !tiers["canon"] || !tiers["reference"] {
		t.Errorf("the pack should hold Canon and Reference items, has tiers %v", tiers)
	}
}

// TestUntrustedCanonOnTheServedRepository: the Canon tools are labeled on a
// server with an intelligence repository too, as `pyra serve` builds it.
func TestUntrustedCanonOnTheServedRepository(t *testing.T) {
	testkit.HermeticGit(t)
	root := testkit.CompatGoRepo(t)
	s := indexedServer(t, root, false)
	s.untrustedCanon = true
	if text := callCompatTool(t, s, "get_artifact", map[string]any{"id": "OKF-0000000C0G01"}); !strings.Contains(text, `"trust": "repository"`) {
		t.Errorf("get_artifact on the served repository is not labeled:\n%s", text)
	}
}

// TestUntrustedCanonOffByDefault (REQ-1104): without the flag, no Canon tool
// result has a trust label or a notice. TestMCPCompatGolden pins the pack's
// bytes.
func TestUntrustedCanonOffByDefault(t *testing.T) {
	s := untrustedServer(t, relatedCanon(t), false)
	for _, c := range canonCalls {
		text := callCompatTool(t, s, c.tool, c.args)
		if strings.Contains(text, `"trust"`) || strings.Contains(text, `"notice"`) {
			t.Errorf("%s labels Canon without --untrusted-canon:\n%s", c.tool, text)
		}
	}
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// TestUntrustedCanonLabelsAnAncestorArtifact: get_artifact's pointer to an
// artifact in a parent store names a Canon entry, so it is labeled too.
func TestUntrustedCanonLabelsAnAncestorArtifact(t *testing.T) {
	parent := relatedCanon(t)
	writeFile(t, parent, ".okf/config.yaml", "{}\n")
	child := parent + "/module"
	writeFile(t, child, "canon/adr-009.md", "---\nschema_version: 1\nid: OKF-2222222222CC\ntype: decision\n---\n\n# Module\n\n## Status\n\nAccepted\n\n## Context\n\nc\n\n## Decision\n\nd\n\n## Consequences\n\nx\n")
	for _, on := range []bool{false, true} {
		text := callCompatTool(t, untrustedServer(t, child, on), "get_artifact", map[string]any{"id": "OKF-0000000000AA"})
		if !strings.Contains(text, `"cross_module": true`) {
			t.Fatalf("the parent store's artifact did not resolve:\n%s", text)
		}
		if got := strings.Contains(text, `"trust": "repository"`); got != on {
			t.Errorf("UntrustedCanon=%v: ancestor pointer labeled = %v\n%s", on, got, text)
		}
	}
}
