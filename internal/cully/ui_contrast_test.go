package cully

import (
	"os/exec"
	"testing"
)

// The colour tokens in ui_static are generated from per-theme inputs; scripts/ui-contrast.js evaluates
// the real stylesheets and fails when a text, icon, focus-ring or status pair drops under WCAG 2.x
// thresholds in any theme (including prefers-contrast: more). Skipped where node is not installed.
func TestUIContrastMatrix(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	out, err := exec.Command(node, "../../scripts/ui-contrast.js").CombinedOutput()
	if err != nil {
		t.Fatalf("ui-contrast.js failed:\n%s", out)
	}
}
