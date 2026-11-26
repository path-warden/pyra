// Package testkit holds shared test helpers for the determinism and offline
// invariants that intelligence-plane specs require (for example
// OKF-27TJ9XVBF6DY REQ-704 and REQ-705). It is imported only from _test.go files.
package testkit

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"testing"
)

// ErrNetworkDenied is returned by the transport WithNoNetwork installs.
var ErrNetworkDenied = errors.New("testkit: network access denied")

type deniedTransport struct {
	mu    sync.Mutex
	calls []string
}

func (d *deniedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	d.mu.Lock()
	d.calls = append(d.calls, r.URL.String())
	d.mu.Unlock()
	return nil, ErrNetworkDenied
}

// WithNoNetwork replaces http.DefaultTransport with a transport that refuses
// every request, restores it when the test ends, and fails the test if any
// request was attempted. Tests using it must not call t.Parallel.
func WithNoNetwork(t testing.TB) {
	t.Helper()
	orig := http.DefaultTransport
	denied := &deniedTransport{}
	http.DefaultTransport = denied
	t.Cleanup(func() {
		http.DefaultTransport = orig
		denied.mu.Lock()
		defer denied.mu.Unlock()
		if len(denied.calls) > 0 {
			t.Errorf("unexpected network access: %v", denied.calls)
		}
	})
}

// AssertDeterministic runs run twice and fails unless both outputs are
// byte-identical. When ignoreFields is non-empty the outputs must be JSON; every
// object key named in ignoreFields is removed at any depth before comparing
// (for example timing fields).
func AssertDeterministic(t testing.TB, run func() []byte, ignoreFields ...string) {
	t.Helper()
	first, second := run(), run()
	if len(ignoreFields) > 0 {
		var err error
		if first, err = stripFields(first, ignoreFields); err != nil {
			t.Fatalf("first output is not JSON: %v", err)
		}
		if second, err = stripFields(second, ignoreFields); err != nil {
			t.Fatalf("second output is not JSON: %v", err)
		}
	}
	if string(first) != string(second) {
		t.Fatalf("output is not deterministic:\n--- first\n%s\n--- second\n%s", first, second)
	}
}

func stripFields(data []byte, fields []string) ([]byte, error) {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	drop := make(map[string]bool, len(fields))
	for _, f := range fields {
		drop[f] = true
	}
	return json.Marshal(strip(v, drop))
}

func strip(v any, drop map[string]bool) any {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			if drop[k] {
				delete(x, k)
				continue
			}
			x[k] = strip(child, drop)
		}
		return x
	case []any:
		for i := range x {
			x[i] = strip(x[i], drop)
		}
		return x
	default:
		return v
	}
}

// longFloat matches a decimal literal with more than nine digits after the
// point.
var longFloat = regexp.MustCompile(`-?\d+\.\d{10,}`)

// RoundLongFloats rounds every decimal literal in data that has more than nine
// digits after the point to nine. Goldens use it so that they do not depend on
// the last bits of a floating-point result, which can differ between
// architectures (the Go compiler may fuse a multiply and an add on arm64).
func RoundLongFloats(data []byte) []byte {
	return longFloat.ReplaceAllFunc(data, func(m []byte) []byte {
		f, err := strconv.ParseFloat(string(m), 64)
		if err != nil {
			return m
		}
		return []byte(strconv.FormatFloat(f, 'f', 9, 64))
	})
}
