package hookctx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// Deadline bounds every context hook (REQ-303).
const Deadline = 2 * time.Second

// maxPayloadBytes bounds how much stdin a hook reads.
const maxPayloadBytes = 4 << 20

// DebugEnv names the environment variable that sends hook errors to stderr.
const DebugEnv = "PYRA_HOOK_DEBUG"

// Invocation is one `pyra hooks run` call.
type Invocation struct {
	Host, Event string
	Stdin       io.Reader
	Stdout      io.Writer
	Stderr      io.Writer
	// Dir is the process working directory, used when the payload has no cwd.
	Dir string
	// Debug sends errors to Stderr (default: PYRA_HOOK_DEBUG=1).
	Debug bool
	// Deadline overrides the 2-second deadline (tests only).
	Deadline time.Duration
	// Config overrides the configuration seams; BriefingMaxChars is read from
	// the store when zero.
	Config Config
}

// Invoke runs a context hook end to end. It never returns an error and never
// panics: on a parse error, store error, timeout, or panic it writes nothing to
// Stdout, optionally reports the cause on Stderr, and the caller exits 0
// (REQ-302–REQ-304).
func Invoke(ctx context.Context, inv Invocation) {
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := inv.Deadline
	if deadline <= 0 {
		deadline = Deadline
	}
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()

	type result struct {
		out    []byte
		commit func() error
		err    error
	}
	done := make(chan result, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- result{err: fmt.Errorf("panic: %v", r)}
			}
		}()
		out, o, err := invoke(ctx, inv)
		done <- result{out: out, commit: o.Commit, err: err}
	}()

	var res result
	select {
	case res = <-done:
	case <-ctx.Done():
		res = result{err: fmt.Errorf("hook exceeded %s: %w", deadline, ctx.Err())}
	}
	if res.err == nil && ctx.Err() != nil {
		res = result{err: ctx.Err()}
	}
	if res.err != nil {
		if inv.Debug && inv.Stderr != nil {
			_, _ = fmt.Fprintf(inv.Stderr, "pyra hooks run %s --host %s: %v\n", inv.Event, inv.Host, res.err)
		}
		return
	}
	if len(res.out) == 0 || inv.Stdout == nil {
		return
	}
	if _, err := inv.Stdout.Write(res.out); err != nil {
		if inv.Debug && inv.Stderr != nil {
			_, _ = fmt.Fprintf(inv.Stderr, "pyra hooks run %s --host %s: write: %v\n", inv.Event, inv.Host, err)
		}
		return
	}
	// The notice reached the host; only now record it as cited.
	if err := res.commit(); err != nil && inv.Debug && inv.Stderr != nil {
		_, _ = fmt.Fprintf(inv.Stderr, "pyra hooks run %s --host %s: save session state: %v\n", inv.Event, inv.Host, err)
	}
}

func invoke(ctx context.Context, inv Invocation) ([]byte, Output, error) {
	host, err := ParseHost(inv.Host)
	if err != nil {
		return nil, Output{}, err
	}
	event, err := ParseEvent(inv.Event)
	if err != nil {
		return nil, Output{}, err
	}
	var stdin []byte
	if inv.Stdin != nil {
		stdin, err = readAll(ctx, inv.Stdin)
		if err != nil {
			return nil, Output{}, err
		}
	}
	p, err := Parse(host, event, stdin)
	if err != nil {
		return nil, Output{}, err
	}
	dir := p.Cwd
	if dir == "" {
		dir = inv.Dir
	}
	if dir == "" {
		if dir, err = os.Getwd(); err != nil {
			return nil, Output{}, err
		}
	}
	root, err := FindRoot(dir)
	if err != nil {
		return nil, Output{}, err
	}
	cfg := inv.Config
	if cfg.BriefingMaxChars <= 0 {
		cfg.BriefingMaxChars = LoadConfig(root).BriefingMaxChars
	}
	out, err := Run(ctx, root, host, event, p, cfg)
	if err != nil {
		return nil, Output{}, err
	}
	return Render(host, event, out), out, nil
}

// readAll reads stdin within the hook deadline; a host that never closes
// stdin cannot hold the hook past it.
func readAll(ctx context.Context, r io.Reader) ([]byte, error) {
	type chunk struct {
		b   []byte
		err error
	}
	ch := make(chan chunk, 1)
	go func() {
		b, err := io.ReadAll(io.LimitReader(r, maxPayloadBytes+1))
		ch <- chunk{b, err}
	}()
	select {
	case c := <-ch:
		if c.err != nil {
			return nil, c.err
		}
		if len(c.b) > maxPayloadBytes {
			return nil, errors.New("hook payload too large")
		}
		return c.b, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
