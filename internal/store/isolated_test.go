package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/chasedputnam/pyra/internal/canon/relate"
	"github.com/chasedputnam/pyra/internal/config"
)

const childArtifact = `---
schema_version: 1
id: OKF-TESTCHILD01
type: decision
---

# Child Decision

## Status

Accepted

## Context

Builds on the shared decision.

## Decision

We SHALL build on it.

## Consequences

Consistent.

## Related Decisions

OKF-TESTANCESTOR
`

// TestLoadIsolatedSkipsAncestorStores: Load resolves a missing relationship
// target from an .okf store in a directory above the store, and LoadIsolated
// must not, because a store materialized into a temporary directory has
// directories above it that anyone can write (OKF-GRGF6NN9NVWE REQ-102).
func TestLoadIsolatedSkipsAncestorStores(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, ".okf/config.yaml", "repository_key: OKF\ncanon_roots:\n  - canon\n")
	writeFixture(t, root, "canon/shared/design.md", testArtifact)
	child := filepath.Join(root, "child")
	writeFixture(t, root, "child/canon/d.md", childArtifact)
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	issue := func(s *Store) string {
		for _, r := range s.rels {
			if r.Target == "OKF-TESTANCESTOR" {
				return r.Issue
			}
		}
		t.Fatal("the child's relationship is missing")
		return ""
	}
	normal, err := Load(child, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = normal.Close() }()
	if got := issue(normal); got != "" {
		t.Fatalf("control: Load left the ancestor reference unresolved (%q); this test proves nothing", got)
	}
	isolated, err := LoadIsolated(child, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = isolated.Close() }()
	if got := issue(isolated); got != relate.CodeTargetNotFound {
		t.Fatalf("LoadIsolated resolved the reference from an ancestor store (issue %q)", got)
	}
}
