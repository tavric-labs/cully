package cully

import (
	"regexp"
	"strings"
	"testing"
)

// The Inbox page is built from three files that must stay wired into the page and follow the UI rules:
// DOM built with h() (no markup parsing), colour from theme tokens only.
func TestInboxAssetsAreWiredAndFollowTheRules(t *testing.T) {
	html, err := uiStaticFS.ReadFile("ui_static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`href="/inbox.css"`, `src="/inbox.js"`, `id="view-inbox"`, `id="inbox"`} {
		if !strings.Contains(string(html), want) {
			t.Fatalf("index.html lacks %q", want)
		}
	}
	js, err := uiStaticFS.ReadFile("ui_static/inbox.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function"} {
		if strings.Contains(string(js), banned) {
			t.Fatalf("inbox.js uses %s", banned)
		}
	}
	// what a desktop notification may carry: a clipped title and fixed phrases, never the command or the prompt
	for _, want := range []string{"renotify", "document.hidden", "tag"} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("inbox.js lacks %q in the desktop notification path", want)
		}
	}
	css, err := uiStaticFS.ReadFile("ui_static/inbox.css")
	if err != nil {
		t.Fatal(err)
	}
	if m := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|rgba?\(|hsla?\(`).FindString(strings.ReplaceAll(string(css), "#view-", "")); m != "" {
		t.Fatalf("inbox.css has a literal colour %q: use the theme tokens", m)
	}
	app, _ := uiStaticFS.ReadFile("ui_static/app.js")
	if !strings.Contains(string(app), "name: 'inbox'") {
		t.Fatal("app.js has no #/inbox route")
	}
}

// The Snoozed filter must explain itself when nothing is snoozed instead of showing a blank list.
func TestInboxSnoozedFilterHasEmptyState(t *testing.T) {
	js, err := uiStaticFS.ReadFile("ui_static/inbox.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"f === 'snoozed' && shown.length", "Nothing is snoozed"} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("inbox.js lacks %q", want)
		}
	}
}
