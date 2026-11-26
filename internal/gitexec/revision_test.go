package gitexec

import (
	"errors"
	"strings"
	"testing"
)

func TestCheckRevision(t *testing.T) {
	for _, ok := range []string{"HEAD", "HEAD~1", "main", "origin/main", "v1.2.0", "abc123", "HEAD^{commit}", "@{upstream}"} {
		if err := CheckRevision(ok); err != nil {
			t.Errorf("CheckRevision(%q) = %v, want nil", ok, err)
		}
	}
	for ref, reason := range map[string]string{
		"":                       "is required",
		"-x":                     "start with '-'",
		"--output=/tmp/x":        "start with '-'",
		"a..b":                   "single revision",
		"a...b":                  "single revision",
		"HEAD x":                 "whitespace",
		"HEAD\n":                 "whitespace",
		"HEAD\x7f":               "control",
		strings.Repeat("a", 300): "too long",
	} {
		err := CheckRevision(ref)
		var re *RevisionError
		if !errors.As(err, &re) || !strings.Contains(re.Reason, reason) {
			t.Errorf("CheckRevision(%q) = %v, want a reason containing %q", ref, err, reason)
		}
	}
	if msg := CheckRevision("HEAD\n").Error(); !strings.Contains(msg, `"HEAD\x0a"`) {
		t.Errorf("error %q must quote the value with control characters escaped", msg)
	}
}
