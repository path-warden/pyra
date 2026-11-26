package intelligence

import "testing"

// TestForbiddenImport_CanonMayNotImportIntelengine pins OKF-27TJ9XVBF6DY REQ-702:
// no package under internal/canon may import internal/intelengine.
func TestForbiddenImport_CanonMayNotImportIntelengine(t *testing.T) {
	if !forbiddenImport("internal/canon/gate/gate.go", modulePath+"/internal/canon/gate", modulePath+"/internal/intelengine") {
		t.Fatal("canon importing internal/intelengine must be forbidden")
	}
	if forbiddenImport("internal/cli/serve.go", modulePath+"/internal/cli", modulePath+"/internal/intelengine") {
		t.Fatal("faces outside the authority path may import internal/intelengine")
	}
}
