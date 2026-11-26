package gitexec

import (
	"context"
	"slices"
	"testing"

	"github.com/chasedputnam/pyra/internal/testkit"
)

// TestHostileRepositoryRunsNothing proves that no runner entry point executes a
// command that a repository's local configuration names (REQ-202, REQ-205).
//
// Each vector is first triggered with plain git, so the test proves the vector
// is live on this git version before it proves the runner blocks it.
func TestHostileRepositoryRunsNothing(t *testing.T) {
	h := testkit.NewHostileRepo(t)

	controls := map[string][]string{
		"fsmonitor":     {"status"},
		"external-diff": {"diff"},
		"textconv":      {"diff", "--no-ext-diff", "--", "data.bin"},
	}
	for _, vector := range testkit.HostileVectors {
		h.Reset()
		_, _, _ = h.TryGit(controls[vector]...)
		if !slices.Contains(h.Triggered(), vector) {
			t.Fatalf("control: plain git %v did not run the %s command, so this test cannot prove anything about it", controls[vector], vector)
		}
	}

	r := Runner{Dir: h.Root}
	reads := [][]string{
		{"status", "--porcelain"},
		{"diff"},
		{"diff", "--", "data.bin"},
		{"diff", "--numstat", "HEAD"},
		{"diff", "--name-only", "HEAD"},
		{"log", "-p", "-2"},
		{"log", "--numstat", "-2"},
		{"show", "HEAD"},
	}
	for _, args := range reads {
		h.Reset()
		if _, err := r.Output(args...); err != nil {
			t.Fatalf("Output %v: %v", args, err)
		}
		if _, err := r.OutputContext(context.Background(), args...); err != nil {
			t.Fatalf("OutputContext %v: %v", args, err)
		}
		if err := r.Command(context.Background(), args...).Run(); err != nil {
			t.Fatalf("Command %v: %v", args, err)
		}
		if ran := h.Triggered(); len(ran) > 0 {
			t.Errorf("git %v through the runner ran %v", args, ran)
		}
	}
}
