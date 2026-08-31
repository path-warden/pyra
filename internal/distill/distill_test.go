package distill

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRunPreservesStreamsExitAndRawReference(t *testing.T) {
	r := Run(context.Background(), "sh", []string{"-c", "printf out; printf err >&2; exit 7"}, Config{TempDir: t.TempDir(), MaxOutputBytes: 64})
	if r.ExitCode != 7 || r.Err == nil {
		t.Fatalf("exit=%d err=%v", r.ExitCode, r.Err)
	}
	if string(r.Stdout) != "out" || string(r.Stderr) != "err" || !r.Raw.Available() {
		t.Fatalf("streams/raw not preserved: %+v", r)
	}
	b, err := os.ReadFile(r.Raw.StderrPath)
	if err != nil || string(b) != "err" {
		t.Fatalf("raw stderr: %q %v", b, err)
	}
}
func TestDistillErrorsFirstAndBounded(t *testing.T) {
	s := Distill([]byte("INFO one\nINFO two"), []byte("ERROR bad"), Config{MaxOutputBytes: 12, VerboseClasses: map[string]int{"INFO": 1}})
	if !strings.HasPrefix(s, "[stderr] ERROR") || len(s) > 80 {
		t.Fatalf("bad bounded output: %q", s)
	}
}
func TestRunCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := Run(ctx, "sh", []string{"-c", "sleep 2"}, Config{Timeout: time.Second, TempDir: t.TempDir()})
	if !r.Cancelled {
		t.Fatalf("expected cancellation: %+v", r)
	}
}
