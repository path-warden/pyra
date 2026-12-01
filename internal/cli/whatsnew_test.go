package cli

import (
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/testkit"
)

// OKF-27TJ9XVBF6DY REQ-608: the release notes ship embedded and `pyra whats-new`
// renders them offline.
func TestWhatsNewRendersDepthParityNotesOffline(t *testing.T) {
	testkit.WithNoNetwork(t)
	out, _ := invokeParityCommand(t, t.TempDir(), []string{"whats-new"}, []string{"v1.2.0"}, nil, false)
	for _, want := range []string{"repository intelligence: depth parity", "get_change_risk", "_meta", "partial"} {
		if !strings.Contains(out, want) {
			t.Errorf("whats-new v1.2.0 missing %q:\n%s", want, out)
		}
	}
}
