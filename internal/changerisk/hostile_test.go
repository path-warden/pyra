package changerisk

import (
	"slices"
	"testing"

	"github.com/chasedputnam/pyra/internal/changegate"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// TestHostileRepositoryEntryPoints runs the gate's change-source and
// change-risk entry points on a repository whose configuration names a
// command for every hostile vector, and asserts that none of them runs
// (OKF-GRGF6NN9NVWE REQ-205). gitexec's own test covers each runner call; this
// one covers what Pyra actually asks git to do.
func TestHostileRepositoryEntryPoints(t *testing.T) {
	h := testkit.NewHostileRepo(t)
	_, _, _ = h.TryGit("diff", "--name-only", "HEAD")
	if !slices.Contains(h.Triggered(), "fsmonitor") {
		t.Skip("plain `git diff HEAD` does not run the file-system monitor on this git version")
	}

	h.Reset()
	if _, err := changegate.ChangedFiles(h.Root, changegate.Source{Kind: changegate.SourceSince, Ref: "HEAD"}); err != nil {
		t.Fatal(err)
	}
	if ran := h.Triggered(); len(ran) > 0 {
		t.Errorf("changegate.ChangedFiles since HEAD ran %v", ran)
	}

	for _, ch := range []Change{
		{Mode: ModeSince, Ref: "HEAD"},
		{Mode: ModeCommit, SHA: "HEAD"},
		{Mode: ModeRange, Base: "HEAD~1", Head: "HEAD"},
	} {
		h.Reset()
		if _, err := Assess(h.Root, h.Root, ch, nil, codeintel.NewOps(nil, h.Root), Options{}); err != nil {
			t.Fatal(err)
		}
		if ran := h.Triggered(); len(ran) > 0 {
			t.Errorf("Assess %+v ran %v", ch, ran)
		}
	}
}
