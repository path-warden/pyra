// Package distill runs commands and produces bounded, reversible output for agent clients.
package distill

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/chasedputnam/pyra/internal/statepath"
)

type Config struct {
	Timeout        time.Duration
	MaxOutputBytes int
	VerboseClasses map[string]int
	TempDir        string
}

// RawOutput identifies the private files containing the complete command streams.
// The files intentionally outlive Run so callers can inspect output that was
// truncated from Result.Distilled.
type RawOutput struct{ StdoutPath, StderrPath string }

type Result struct {
	Stdout, Stderr                                []byte
	ExitCode                                      int
	Err                                           error
	TimedOut, Cancelled                           bool
	Raw                                           RawOutput
	Distilled                                     string
	InputBytes, OutputBytes, EstimatedTokensSaved int
}

func (r RawOutput) Available() bool { return r.StdoutPath != "" || r.StderrPath != "" }

// Run executes command without invoking a shell. Raw streams are retained in private files.
func Run(ctx context.Context, command string, args []string, cfg Config) Result {
	if cfg.MaxOutputBytes <= 0 {
		cfg.MaxOutputBytes = 16 * 1024
	}
	runctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if cfg.Timeout > 0 {
		runctx, cancel = context.WithTimeout(ctx, cfg.Timeout)
		defer cancel()
	}
	dir, err := statepath.MkdirTemp(cfg.TempDir, "pyra-distill-")
	if err != nil {
		return Result{Err: err, ExitCode: -1}
	}
	outPath := filepath.Join(dir, "stdout")
	errPath := filepath.Join(dir, "stderr")
	outFile, err := statepath.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return Result{Err: err, ExitCode: -1}
	}
	errFile, e := statepath.OpenFile(errPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if e != nil {
		_ = outFile.Close()
		return Result{Err: e, ExitCode: -1}
	}
	cmd := exec.CommandContext(runctx, command, args...)
	cmd.Stdout, cmd.Stderr = outFile, errFile
	runErr := cmd.Run()
	_ = outFile.Close()
	_ = errFile.Close()
	stdout, _ := os.ReadFile(outPath)
	stderr, _ := os.ReadFile(errPath)
	result := Result{Stdout: stdout, Stderr: stderr, Err: runErr, ExitCode: -1, Raw: RawOutput{outPath, errPath}}
	if cmd.ProcessState != nil {
		result.ExitCode = cmd.ProcessState.ExitCode()
	}
	result.TimedOut = errors.Is(runctx.Err(), context.DeadlineExceeded)
	result.Cancelled = errors.Is(runctx.Err(), context.Canceled)
	result.Distilled = Distill(stdout, stderr, cfg)
	result.InputBytes = len(stdout) + len(stderr)
	result.OutputBytes = len(result.Distilled)
	result.EstimatedTokensSaved = (result.InputBytes - result.OutputBytes) / 4
	if result.EstimatedTokensSaved < 0 {
		result.EstimatedTokensSaved = 0
	}
	return result
}

func Distill(stdout, stderr []byte, cfg Config) string {
	lines := make([]string, 0)
	add := func(data []byte, isErr bool) {
		s := strings.TrimRight(string(data), "\n")
		if s == "" {
			return
		}
		for _, line := range strings.Split(s, "\n") {
			if isErr {
				lines = append(lines, "[stderr] "+line)
			} else {
				lines = append(lines, line)
			}
		}
	}
	add(stderr, true)
	add(stdout, false)
	if len(cfg.VerboseClasses) > 0 {
		counts := map[string]int{}
		filtered := lines[:0]
		for _, line := range lines {
			key := strings.SplitN(strings.TrimPrefix(line, "[stderr] "), " ", 2)[0]
			if max, ok := cfg.VerboseClasses[key]; ok {
				if counts[key] >= max {
					continue
				}
				counts[key]++
			}
			filtered = append(filtered, line)
		}
		lines = filtered
	}
	text := strings.Join(lines, "\n")
	limit := cfg.MaxOutputBytes
	if limit <= 0 {
		limit = 16 * 1024
	}
	if limit < 64 {
		limit = 64
	}
	if len(text) > limit {
		text = text[:limit] + "\n[truncated; raw output retained]"
	}
	return text
}
