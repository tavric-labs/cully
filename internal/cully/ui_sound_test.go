package cully

import (
	"strings"
	"testing"
)

// The sounds are WebAudio in the page, so these checks read the shipped scripts for the behaviour that matters:
// audio is unlocked by a first gesture, the new kinds exist, the switches are saved, and the hooks are in place.
// The behaviour itself is exercised in a browser (see the pull request).
func TestPopupSoundsAreWiredIntoTheShippedScripts(t *testing.T) {
	read := func(name string) string {
		b, err := uiStaticFS.ReadFile("ui_static/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	inbox, app := read("inbox.js"), read("app.js")
	for _, want := range []string{
		"'pointerdown', 'keydown'", "unlockAudio", // sound is made on the first click or key press
		"Click anywhere on the page once to turn sound on", "Test sound", "ib-sound-hint",
		"chimeFinished", "chimeProblems", "chimeProposals", "Finished tasks", "Problems and approvals", "Proposals and dialogs",
		"'finished-soft'", "propose:", "dialog:", "tick:", "CHIME_GAP = 1200", "CHIME_RANK",
		"/api/agent-suggestions", "/api/job-suggestions", "seenProposals", "proposalsSeeded",
		"dndOn()", "CHIME_PAGE",
	} {
		if !strings.Contains(inbox, want) {
			t.Errorf("inbox.js lacks %q", want)
		}
	}
	for _, want := range []string{"window.CullyInbox.chime(k)", "window.CullyInbox.chime('dialog')"} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
	// An approval request has its own alert, and a plain toast is silent.
	if !strings.Contains(app, "!t.classList.contains('urgent')") || !strings.Contains(app, "a plain message stays silent") {
		t.Error("toast chimes must skip urgent toasts and plain messages")
	}
	// A finished task is no longer silent while the tab is visible.
	if strings.Contains(inbox, "document.hidden || it.kind !== 'finished'") {
		t.Error("finished tasks should chime while visible too")
	}
}
