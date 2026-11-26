package store

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFixture(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const testArtifact = `---
schema_version: 1
id: OKF-TESTANCESTOR
type: decision
---

# Test Decision

## Status

Accepted

## Context

Shared decision.

## Decision

We SHALL share.

## Consequences

Better.
`

func TestResolveAncestor_Found(t *testing.T) {
	root := t.TempDir()
	// Parent store at root with a shared artifact.
	writeFixture(t, root, ".okf/config.yaml", "repository_key: OKF\ncanon_roots:\n  - canon\n")
	writeFixture(t, root, "canon/shared/design.md", testArtifact)
	// Child store at root/services/auth.
	writeFixture(t, root, "services/auth/.okf/config.yaml", "repository_key: OKF\ncanon_roots:\n  - canon\n")
	if err := os.MkdirAll(filepath.Join(root, "services/auth/canon"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Stop walk at root by placing .git.
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	path, found := ResolveAncestor(filepath.Join(root, "services/auth"), "OKF-TESTANCESTOR")
	if !found {
		t.Fatal("expected ancestor artifact to be found")
	}
	if path == "" {
		t.Fatal("expected non-empty artifact path")
	}
}

func TestResolveAncestor_NotFound(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, ".okf/config.yaml", "repository_key: OKF\ncanon_roots:\n  - canon\n")
	writeFixture(t, root, "canon/shared/design.md", testArtifact)
	writeFixture(t, root, "services/auth/.okf/config.yaml", "repository_key: OKF\ncanon_roots:\n  - canon\n")
	if err := os.MkdirAll(filepath.Join(root, "services/auth/canon"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, found := ResolveAncestor(filepath.Join(root, "services/auth"), "OKF-NONEXISTENT99")
	if found {
		t.Fatal("expected artifact to not be found")
	}
}

func TestResolveAncestor_CorruptAncestor(t *testing.T) {
	root := t.TempDir()
	// Corrupt YAML at root level.
	writeFixture(t, root, ".okf/config.yaml", "{{{{not valid yaml")
	writeFixture(t, root, "services/auth/.okf/config.yaml", "repository_key: OKF\ncanon_roots:\n  - canon\n")
	if err := os.MkdirAll(filepath.Join(root, "services/auth/canon"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, found := ResolveAncestor(filepath.Join(root, "services/auth"), "OKF-TESTANCESTOR")
	if found {
		t.Fatal("corrupt ancestor should not resolve artifacts")
	}
}

func TestResolveAncestor_StopsAtGitRoot(t *testing.T) {
	root := t.TempDir()
	// Place .git inside a middle directory — walk should stop there.
	writeFixture(t, root, "repo/.git/.gitkeep", "")
	writeFixture(t, root, "repo/.okf/config.yaml", "repository_key: OKF\ncanon_roots:\n  - canon\n")
	writeFixture(t, root, "repo/canon/art.md", testArtifact)
	// Place another store above the .git boundary (should NOT be reached).
	writeFixture(t, root, ".okf/config.yaml", "repository_key: OKF\ncanon_roots:\n  - canon\n")
	writeFixture(t, root, "canon/above.md", `---
schema_version: 1
id: OKF-ABOVEGITROOT
type: decision
---

# Above

## Status

Accepted

## Context

Above git root.

## Decision

We SHALL not reach this.

## Consequences

None.
`)
	// Child store inside the repo.
	writeFixture(t, root, "repo/child/.okf/config.yaml", "repository_key: OKF\ncanon_roots:\n  - canon\n")
	if err := os.MkdirAll(filepath.Join(root, "repo/child/canon"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Should find the artifact in repo/ (inside .git boundary).
	path, found := ResolveAncestor(filepath.Join(root, "repo/child"), "OKF-TESTANCESTOR")
	if !found {
		t.Fatal("expected ancestor artifact inside git boundary to be found")
	}
	if path == "" {
		t.Fatal("expected non-empty path")
	}

	// Should NOT find the artifact above the .git boundary.
	_, found = ResolveAncestor(filepath.Join(root, "repo/child"), "OKF-ABOVEGITROOT")
	if found {
		t.Fatal("walk should stop at .git boundary, not find artifacts above it")
	}
}
