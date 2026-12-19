package cully

import (
	"os"
	"strings"
	"testing"
)

// A toggle whose label changes must not also carry aria-pressed or aria-expanded (screen readers would say
// the state twice), a folded code block says how long it is, and find reopens it through its own button.
func TestThreadCodeBlockToggles(t *testing.T) {
	b, err := os.ReadFile("ui_static/thread.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, want := range []string{"'Expand (' + plural(lines, 'line') + ')'", "wrap.disabled = off", "fb.click()"} {
		if !strings.Contains(src, want) {
			t.Errorf("thread.js lacks %q", want)
		}
	}
	for _, bad := range []string{"'aria-pressed': 'false', title: 'Wrap long lines'", "'aria-expanded': 'true', title: 'Collapse this code block'", "T.hideBtn.setAttribute('aria-pressed'"} {
		if strings.Contains(src, bad) {
			t.Errorf("thread.js still has %q", bad)
		}
	}
}
