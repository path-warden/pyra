package changegate

import (
	"reflect"
	"testing"
)

func TestGoverning_MatchesGateResolution(t *testing.T) {
	root := t.TempDir()
	canonDecision(t, root, "canon/b.md", "OKF-00000000000B", "The file x/b.go and x/a.go are governed.")
	canonDecision(t, root, "canon/a.md", "OKF-00000000000A", "The file x/a.go is governed.")
	s := loadStore(t, root)

	got := Governing(s, []string{"x/b.go", "x/a.go", "x/none.go"})
	var pairs [][2]string
	for _, f := range got {
		pairs = append(pairs, [2]string{f.File, f.Artifact})
	}
	want := [][2]string{{"x/a.go", "OKF-00000000000A"}, {"x/a.go", "OKF-00000000000B"}, {"x/b.go", "OKF-00000000000B"}}
	if !reflect.DeepEqual(pairs, want) {
		t.Errorf("Governing = %v, want %v", pairs, want)
	}
	// Exactly the files the gate reports as governed changes.
	if n := len(Evaluate(s, nil, []string{"x/b.go", "x/a.go", "x/none.go"})); n != len(want) {
		t.Errorf("gate reports %d governed findings, Governing %d", n, len(want))
	}
	if Governing(s, nil) != nil || Governing(nil, []string{"x/a.go"}) != nil {
		t.Error("empty input must yield nil")
	}
	for status, want := range map[string]bool{"Accepted": true, "": true, "Proposed": false, "superseded": false} {
		if IsGoverningStatus(status) != want {
			t.Errorf("IsGoverningStatus(%q) != %v", status, want)
		}
	}
}
