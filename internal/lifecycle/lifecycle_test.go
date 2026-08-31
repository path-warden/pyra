package lifecycle

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

type testSink struct {
	n     int
	event Event
}

func (s *testSink) Emit(e Event) error { s.n++; s.event = e; return nil }
func TestTokenLifecycleAndPermissions(t *testing.T) {
	p := filepath.Join(t.TempDir(), "private", "token")
	s := NewTokenStore(p)
	tok, exp, e := s.Issue(time.Hour)
	if e != nil || tok == "" || !s.Validate(tok) {
		t.Fatal(e)
	}
	if exp.IsZero() {
		t.Fatal("missing expiry")
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0600 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
	if st, _ := os.Stat(filepath.Dir(p)); st.Mode().Perm() != 0700 {
		t.Fatalf("dir mode %o", st.Mode().Perm())
	}
	if s.Validate(tok, time.Now().Add(2*time.Hour)) {
		t.Fatal("expired token accepted")
	}
	if e := s.Revoke(); e != nil {
		t.Fatal(e)
	}
	if s.Validate(tok) {
		t.Fatal("revoked token accepted")
	}
}
func TestTelemetryDisabledAndAllowlist(t *testing.T) {
	sink := &testSink{}
	tel := NewTelemetry(sink)
	if e := tel.Record(CounterRequests, 1); e != nil || sink.n != 0 {
		t.Fatal("disabled telemetry emitted")
	}
	tel.SetConsent(TelemetryEnabled)
	if e := tel.Record(CounterRequests, 2); e != nil || sink.n != 1 || sink.event.Value != 2 {
		t.Fatal("enabled counter missing")
	}
	if e := tel.Record(Counter("path"), 1); e == nil {
		t.Fatal("forbidden counter accepted")
	}
}
func TestPersistentTelemetryAndUsageLedger(t *testing.T) {
	root := t.TempDir()
	sink := &testSink{}
	telemetry := NewPersistentTelemetry(root, sink)
	if telemetry.Status() != TelemetryDisabled {
		t.Fatal("telemetry defaulted on")
	}
	if err := telemetry.Enable(); err != nil {
		t.Fatal(err)
	}
	if err := NewPersistentTelemetry(root, sink).Record(CounterQueries, 1); err != nil || sink.n != 1 {
		t.Fatal("persisted telemetry consent not honored")
	}
	if err := telemetry.Disable(); err != nil {
		t.Fatal(err)
	}
	if err := NewPersistentTelemetry(root, sink).Record(CounterQueries, 1); err != nil || sink.n != 1 {
		t.Fatal("disabled telemetry emitted")
	}
	ledger := NewUsageLedger(root)
	if err := ledger.Record(Usage{Provider: "local", Model: "m", InputTokens: 3, OutputTokens: 2, EstimatedCost: 0.25}); err != nil {
		t.Fatal(err)
	}
	summaries := NewUsageLedger(root).Summary()
	if len(summaries) != 1 || summaries[0].Requests != 1 || summaries[0].InputTokens != 3 || summaries[0].EstimatedCost != 0.25 {
		t.Fatalf("usage did not survive restart: %#v", summaries)
	}
	for _, name := range []string{"config", "usage.json"} {
		info, err := os.Stat(filepath.Join(root, ".pyra", "intelligence", name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("%s mode = %o", name, info.Mode().Perm())
		}
	}
}
func TestNotesTraversalAndUninstallCanonPreservation(t *testing.T) {
	if _, e := ReleaseNotes("../v0.0.0"); e == nil {
		t.Fatal("traversal accepted")
	}
	root := t.TempDir()
	if e := os.MkdirAll(filepath.Join(root, ".pyra", "intelligence"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(root, ".pyra", "intelligence", "x"), []byte("x"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.MkdirAll(filepath.Join(root, "canon"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(root, "canon", "keep"), []byte("canon"), 0600); e != nil {
		t.Fatal(e)
	}
	p, e := PlanUninstall(root)
	if e != nil {
		t.Fatal(e)
	}
	if e = p.Apply(); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(root, "canon", "keep")); e != nil {
		t.Fatal("Canon removed")
	}
	if _, e = os.Stat(filepath.Join(root, ".pyra", "intelligence")); !os.IsNotExist(e) {
		t.Fatal("intelligence retained")
	}
}
