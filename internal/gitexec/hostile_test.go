package gitexec

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/testkit"
)

// TestHostileRepositoryRunsNothing proves that no runner entry point executes a
// command that a repository's configuration names (REQ-202, REQ-205, as
// amended).
//
// Each vector is first triggered with plain git, so the test proves the vector
// is live on this git version before it proves the runner blocks it.
func TestHostileRepositoryRunsNothing(t *testing.T) {
	h := testkit.NewHostileRepo(t)
	for _, vector := range testkit.HostileVectors {
		h.Reset()
		_, _, _ = h.TryGit(testkit.HostileControls[vector]...)
		if !slices.Contains(h.Triggered(), vector) {
			t.Fatalf("control: plain git %v did not run the %s command, so this test cannot prove anything about it", testkit.HostileControls[vector], vector)
		}
	}

	r := Runner{Dir: h.Root}
	reads := [][]string{
		{"status", "--porcelain"},
		{"status", "--porcelain", "-z", "--untracked-files=all"},
		{"diff"},
		{"diff", "--", "data.bin"},
		{"diff", "--numstat", "HEAD"},
		{"diff", "--name-only", "HEAD"},
		{"log", "-p", "-2"},
		{"log", "--numstat", "-2"},
		{"log", "-1", "--format=%cI", "signed"},
		{"log", "-1", "signed"},
		{"show", "HEAD"},
		{"show", "signed"},
	}
	for _, args := range reads {
		h.Reset()
		if _, err := r.Output(args...); err != nil {
			t.Fatalf("Output %v: %v", args, err)
		}
		if _, err := r.OutputContext(context.Background(), args...); err != nil {
			t.Fatalf("OutputContext %v: %v", args, err)
		}
		cmd, err := r.Command(context.Background(), args...)
		if err != nil {
			t.Fatalf("Command %v: %v", args, err)
		}
		if err := cmd.Run(); err != nil {
			t.Fatalf("Command %v: run: %v", args, err)
		}
		if ran := h.Triggered(); len(ran) > 0 {
			t.Errorf("git %v through the runner ran %v", args, ran)
		}
	}
}

// TestHostileColorDoesNotReachOutput: a repository's color.ui=always colors
// plain git's output, and must not color what Pyra parses.
func TestHostileColorDoesNotReachOutput(t *testing.T) {
	h := testkit.NewHostileRepo(t)
	plain, _, _ := h.TryGit("log", "-2", "--decorate", "--stat")
	if !strings.Contains(plain, "\x1b[") {
		t.Fatal("control: color.ui=always did not color plain git output")
	}
	out, err := Runner{Dir: h.Root}.Output("log", "-2", "--decorate", "--stat")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "\x1b[") {
		t.Fatalf("runner output is colored:\n%q", out)
	}
}

// TestFilterNameWithEqualsIsRefused: a driver name containing "=" cannot be
// overridden through -c, so the runner refuses to start git rather than leave
// the filter live.
func TestFilterNameWithEqualsIsRefused(t *testing.T) {
	r := testkit.NewGitRepo(t)
	r.Commit("seed", map[string]string{"a.txt": "a\n"})
	r.Git("config", "filter.a=b.clean", "cat")
	_, err := Runner{Dir: r.Root}.Output("status")
	if err == nil || !strings.Contains(err.Error(), "filter") {
		t.Fatalf("err = %v, want a refusal that names the filter", err)
	}
	if _, err := (Runner{Dir: r.Root}).Command(context.Background(), "status"); err == nil {
		t.Fatal("Command must refuse too")
	}
}

// TestFilterProbeSeesConfigurationChanges: the probe result is cached per
// repository, and a change to .git/config must invalidate it, or a filter
// added after the first call would run.
func TestFilterProbeSeesConfigurationChanges(t *testing.T) {
	r := testkit.NewGitRepo(t)
	r.Commit("seed", map[string]string{".gitattributes": "f.txt filter=late\n", "f.txt": "one\n"})
	runner := Runner{Dir: r.Root}
	if _, err := runner.Output("status", "--porcelain"); err != nil { // caches "no filters"
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "ran")
	script := filepath.Join(t.TempDir(), "late.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch '"+marker+"'\ncat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.Git("config", "filter.late.clean", script)
	if err := os.WriteFile(filepath.Join(r.Root, "f.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Output("status", "--porcelain"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a filter added after the first call ran: the probe cache was not invalidated")
	}
}
