package cully

import (
	"os"
	"strings"
	"testing"
)

func TestListsSavedViewTabsAreKeyboardOperable(t *testing.T) {
	b, err := os.ReadFile("ui_static/lists.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, want := range []string{"tabindex: on ? '0' : '-1'", "ArrowRight: 1", "Home: 'first'"} {
		if !strings.Contains(src, want) {
			t.Fatalf("lists.js saved-view tabs missing %q", want)
		}
	}
}
