package gitexec

import (
	"context"
	"sync"
	"time"
)

// processWaitDelay bounds how long a git command waits, once its context is
// done, for the process to exit and for its output pipes to close. A process
// that git started and that still holds a pipe cannot keep Pyra waiting.
const processWaitDelay = time.Second

var (
	processMu  sync.Mutex
	processCtx context.Context
)

// SetProcessContext makes every git command started after it also stop when
// ctx is done: a running command is killed, and a new one fails without
// starting. A command such as `pyra require --timeout` sets it once, so that
// the deadline reaches every git process without a context in every call
// (OKF-GRGF6NN9NVWE REQ-1303). ClearProcessContext removes it.
func SetProcessContext(ctx context.Context) {
	processMu.Lock()
	defer processMu.Unlock()
	processCtx = ctx
}

// ClearProcessContext removes the process context, so later git commands
// stop only with their caller's context.
func ClearProcessContext() {
	processMu.Lock()
	defer processMu.Unlock()
	processCtx = nil
}

// withProcess returns ctx, also done when the process context is. It reports
// whether a process context is set.
func withProcess(ctx context.Context) (context.Context, bool) {
	proc := currentProcessContext()
	if proc == nil {
		return ctx, false
	}
	merged, cancel := context.WithCancel(ctx)
	// The registration lasts until proc is done, which a command that sets a
	// process context does before it exits.
	context.AfterFunc(proc, cancel)
	return merged, true
}

// processContextSet reports whether a process context is set.
func processContextSet() bool { return currentProcessContext() != nil }

func currentProcessContext() context.Context {
	processMu.Lock()
	defer processMu.Unlock()
	return processCtx
}
