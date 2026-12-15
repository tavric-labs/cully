package cully

import (
	"os"
	"strings"
	"testing"
)

// The composer must say why an option does not apply instead of ignoring it: effort is Claude Code only
// (the server rejects it elsewhere), and the agent's own slash-command note is shown in the menu.
func TestComposerExplainsUnsupportedOptions(t *testing.T) {
	app, err := os.ReadFile("ui_static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	comp, err := os.ReadFile("ui_static/composer.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"const syncEffort", "effortSelect.disabled = !ok", "Effort is not available for "} {
		if !strings.Contains(string(app), want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
	for _, want := range []string{"cx-note", "extCache.delete(key)"} {
		if !strings.Contains(string(comp), want) {
			t.Errorf("composer.js lacks %q", want)
		}
	}
	if err := uiCheckEffort(&uiStartRequest{Effort: "high", Harness: "codex"}); err == nil {
		t.Error("effort for codex must be rejected by the server")
	}
}
