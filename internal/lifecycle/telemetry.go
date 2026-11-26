package lifecycle

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/chasedputnam/pyra/internal/statepath"
)

type Consent bool

const (
	TelemetryDisabled Consent = false
	TelemetryEnabled  Consent = true
)

type Counter string

const (
	CounterRequests  Counter = "requests"
	CounterErrors    Counter = "errors"
	CounterRefreshes Counter = "refreshes"
	CounterQueries   Counter = "queries"
)

// Event contains only anonymous operational counters. Its fields intentionally
// make source, path, query, Canon, finding, and secret data unrepresentable.
type Event struct {
	Counter Counter `json:"counter"`
	Value   uint64  `json:"value"`
}
type EventSink interface{ Emit(Event) error }

// Telemetry stores consent separately from the event sender. A nil sink is
// always safe and means that enabling consent does not itself create network
// activity.
type Telemetry struct {
	mu      sync.RWMutex
	consent Consent
	sink    EventSink
	path    string
}

// NewTelemetry retains the in-memory constructor for callers that do not have
// a repository state directory. Persistent callers should use
// NewTelemetryForRoot.
func NewTelemetry(sink EventSink) *Telemetry { return &Telemetry{sink: sink} }
func telemetryConfigPath(root string) string {
	return statepath.Intelligence(root, "config")
}

// NewTelemetryForRoot loads consent from root/.pyra/intelligence/config.
// Missing, malformed, or unreadable configuration deliberately means disabled.
func NewTelemetryForRoot(root string, sink EventSink) *Telemetry {
	t := &Telemetry{sink: sink, path: telemetryConfigPath(root)}
	if info, e := os.Stat(t.path); e == nil && info.Mode().Perm() == 0600 {
		if b, e := os.ReadFile(t.path); e == nil {
			var c struct {
				Enabled bool `json:"enabled"`
			}
			if json.Unmarshal(b, &c) == nil {
				t.consent = Consent(c.Enabled)
			}
		}
	}
	return t
}

// NewPersistentTelemetry is an explicit alias for callers that want to make
// persistence visible at the call site.
func NewPersistentTelemetry(root string, sink EventSink) *Telemetry {
	return NewTelemetryForRoot(root, sink)
}
func (t *Telemetry) SetConsent(c Consent) { _ = t.setConsent(c) }
func (t *Telemetry) Enable() error        { return t.setConsent(TelemetryEnabled) }
func (t *Telemetry) Disable() error       { return t.setConsent(TelemetryDisabled) }
func (t *Telemetry) setConsent(c Consent) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.path != "" {
		if e := writePrivateJSON(t.path, struct {
			Enabled bool `json:"enabled"`
		}{bool(c)}); e != nil {
			return e
		}
	}
	t.consent = c
	return nil
}
func (t *Telemetry) Consent() Consent { t.mu.RLock(); defer t.mu.RUnlock(); return t.consent }
func (t *Telemetry) Status() Consent  { return t.Consent() }
func (t *Telemetry) Record(counter Counter, value uint64) error {
	switch counter {
	case CounterRequests, CounterErrors, CounterRefreshes, CounterQueries:
	default:
		return errors.New("telemetry counter is not allowed")
	}
	t.mu.RLock()
	enabled, sink := t.consent == TelemetryEnabled, t.sink
	t.mu.RUnlock()
	if !enabled || sink == nil {
		return nil
	}
	return sink.Emit(Event{Counter: counter, Value: value})
}

// Usage is deliberately limited to billing metadata: no prompt, query, path,
// source, or credential can be represented by this type.
type Usage struct {
	Provider      string    `json:"provider"`
	Model         string    `json:"model"`
	InputTokens   uint64    `json:"input_tokens"`
	OutputTokens  uint64    `json:"output_tokens"`
	EstimatedCost float64   `json:"estimated_cost"`
	Timestamp     time.Time `json:"timestamp"`
}
type UsageSummary struct {
	Provider      string  `json:"provider"`
	Model         string  `json:"model"`
	Requests      uint64  `json:"requests"`
	InputTokens   uint64  `json:"input_tokens"`
	OutputTokens  uint64  `json:"output_tokens"`
	EstimatedCost float64 `json:"estimated_cost"`
}
type UsageLedger struct {
	mu      sync.Mutex
	path    string
	entries []Usage
}

func NewUsageLedger(root string) *UsageLedger {
	l := &UsageLedger{path: statepath.Intelligence(root, "usage.json")}
	if info, e := os.Stat(l.path); e == nil && info.Mode().Perm() == 0600 {
		if b, e := os.ReadFile(l.path); e == nil {
			var entries []Usage
			if json.Unmarshal(b, &entries) == nil {
				l.entries = entries
			}
		}
	}
	return l
}
func (l *UsageLedger) RecordUsage(u Usage) error {
	if u.Provider == "" || u.Model == "" {
		return errors.New("usage provider and model are required")
	}
	if u.Timestamp.IsZero() {
		u.Timestamp = time.Now().UTC()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, u)
	return writePrivateJSON(l.path, l.entries)
}
func (l *UsageLedger) Record(u Usage) error { return l.RecordUsage(u) }
func (l *UsageLedger) Entries() []Usage {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Usage(nil), l.entries...)
}
func (l *UsageLedger) Summary() []UsageSummary {
	l.mu.Lock()
	defer l.mu.Unlock()
	m := map[string]UsageSummary{}
	for _, u := range l.entries {
		k := u.Provider + "\x00" + u.Model
		s := m[k]
		s.Provider = u.Provider
		s.Model = u.Model
		s.Requests++
		s.InputTokens += u.InputTokens
		s.OutputTokens += u.OutputTokens
		s.EstimatedCost += u.EstimatedCost
		m[k] = s
	}
	out := make([]UsageSummary, 0, len(m))
	for _, s := range m {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Provider == out[j].Provider {
			return out[i].Model < out[j].Model
		}
		return out[i].Provider < out[j].Provider
	})
	return out
}
func (l *UsageLedger) Summaries() []UsageSummary { return l.Summary() }

func writePrivateJSON(path string, v any) error {
	dir := filepath.Dir(path)
	if err := statepath.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := statepath.Chmod(dir, 0700); err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := statepath.CreateTemp(dir, ".tmp-")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = statepath.Remove(tmpName) }()
	if err = tmp.Chmod(0600); err == nil {
		_, err = tmp.Write(b)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = statepath.Rename(tmpName, path); err != nil {
		return err
	}
	return statepath.Chmod(path, 0600)
}
