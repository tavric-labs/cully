package cully

import (
	"os"
	"strings"
	"testing"
)

// Rebinding a shortcut must stop listening when focus or the pointer moves away, and the empty state of the
// Preferences search must say which filter caused it.
func TestPreferencesShortcutCaptureCancelsAndEmptyStateExplains(t *testing.T) {
	b, err := os.ReadFile("ui_static/prefs.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"addEventListener('focusin', away, true)", "addEventListener('mousedown', away, true)", "removeEventListener('focusin', away, true)", "pf-none-msg", "Untick Changed only"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("prefs.js lacks %q", want)
		}
	}
}
