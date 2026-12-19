package cully

import (
	"os"
	"strings"
	"testing"
)

// At 1024px the header row overflowed after the search and inbox folds, clipping the theme button.
// shell.js must have a last fold step, and the stylesheet must define it.
func TestUIHeaderFoldsToTightStep(t *testing.T) {
	js, err := os.ReadFile("ui_static/shell.js")
	if err != nil {
		t.Fatal(err)
	}
	css, err := os.ReadFile("ui_static/ui-shell.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(js), "'c-inbox', 'c-tight'") {
		t.Fatal("shell.js header fit steps lack c-tight")
	}
	if !strings.Contains(string(css), ".top.c-tight nav#nav > a") {
		t.Fatal("ui-shell.css lacks the c-tight header rules")
	}
}
