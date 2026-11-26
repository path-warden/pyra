package changerisk

import "testing"

func TestTestGap(t *testing.T) {
	existing := map[string]bool{"pkg/a_test.go": true, "web/b.spec.ts": true}
	exists := func(p string) bool { return existing[p] }
	cases := map[string]string{
		"pkg/a.go":      TestGapTested,
		"pkg/c.go":      TestGapUntested,
		"web/b.ts":      TestGapTested,
		"pkg/a_test.go": TestGapUnknown, // a test file needs no test
		"src/lib.rs":    TestGapUnknown, // in-file tests
		"README.md":     TestGapUnknown,
	}
	for path, want := range cases {
		if got := TestGap(path, exists); got != want {
			t.Errorf("TestGap(%q) = %q, want %q", path, got, want)
		}
	}
}
