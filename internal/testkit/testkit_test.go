package testkit

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// recordingTB captures failures so the helpers' own failure paths can be tested.
type recordingTB struct {
	testing.TB
	failed   bool
	messages []string
	cleanups []func()
}

func (r *recordingTB) Helper() {}
func (r *recordingTB) Errorf(format string, args ...any) {
	r.failed = true
	r.messages = append(r.messages, format)
}
func (r *recordingTB) Fatalf(format string, args ...any) {
	r.failed = true
	r.messages = append(r.messages, format)
}
func (r *recordingTB) Cleanup(f func()) { r.cleanups = append(r.cleanups, f) }
func (r *recordingTB) runCleanups() {
	for i := len(r.cleanups) - 1; i >= 0; i-- {
		r.cleanups[i]()
	}
}

func TestWithNoNetwork_DeniesAndReportsRequests(t *testing.T) {
	orig := http.DefaultTransport
	rec := &recordingTB{TB: t}
	WithNoNetwork(rec)
	_, err := http.Get("https://example.invalid/")
	if !errors.Is(err, ErrNetworkDenied) {
		t.Fatalf("request error = %v, want ErrNetworkDenied", err)
	}
	rec.runCleanups()
	if !rec.failed {
		t.Fatal("an attempted request must fail the test")
	}
	if http.DefaultTransport != orig {
		t.Fatal("DefaultTransport was not restored")
	}
}

func TestWithNoNetwork_PassesWithoutRequests(t *testing.T) {
	rec := &recordingTB{TB: t}
	WithNoNetwork(rec)
	rec.runCleanups()
	if rec.failed {
		t.Fatalf("no request was made, but the helper failed: %v", rec.messages)
	}
}

func TestAssertDeterministic(t *testing.T) {
	stable := &recordingTB{TB: t}
	AssertDeterministic(stable, func() []byte { return []byte("same") })
	if stable.failed {
		t.Fatal("identical outputs must pass")
	}

	n := 0
	drifting := &recordingTB{TB: t}
	AssertDeterministic(drifting, func() []byte { n++; return []byte(strings.Repeat("x", n)) })
	if !drifting.failed {
		t.Fatal("differing outputs must fail")
	}

	calls := 0
	ignored := &recordingTB{TB: t}
	AssertDeterministic(ignored, func() []byte {
		calls++
		if calls == 1 {
			return []byte(`{"a":1,"_meta":{"timing_ms":3,"stale":false}}`)
		}
		return []byte(`{"a":1,"_meta":{"timing_ms":9,"stale":false}}`)
	}, "timing_ms")
	if ignored.failed {
		t.Fatalf("differences only in ignored fields must pass: %v", ignored.messages)
	}

	calls = 0
	notIgnored := &recordingTB{TB: t}
	AssertDeterministic(notIgnored, func() []byte {
		calls++
		if calls == 1 {
			return []byte(`{"_meta":{"timing_ms":3,"stale":false}}`)
		}
		return []byte(`{"_meta":{"timing_ms":3,"stale":true}}`)
	}, "timing_ms")
	if !notIgnored.failed {
		t.Fatal("differences outside ignored fields must fail")
	}
}
