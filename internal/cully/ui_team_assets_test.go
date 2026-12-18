package cully

import (
	"regexp"
	"strings"
	"testing"
)

// The Teammates page: wired into the page, DOM built with h() (replies are untrusted), theme tokens only.
func TestTeamPageAssetsAreWiredAndFollowTheRules(t *testing.T) {
	html, err := uiStaticFS.ReadFile("ui_static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`href="/team.css"`, `src="/team.js"`, `id="view-teammates"`, `id="teammates"`} {
		if !strings.Contains(string(html), want) {
			t.Fatalf("index.html lacks %q", want)
		}
	}
	js, err := uiStaticFS.ReadFile("ui_static/team.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", ".style."} {
		if strings.Contains(string(js), banned) {
			t.Fatalf("team.js uses %s", banned)
		}
	}
	for _, want := range []string{"/api/team/history", "/api/team/chat", "preview: true", "focusAct(", "id: 'tm-add-btn'", "'Paused'"} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("team.js lacks %q", want)
		}
	}
	css, err := uiStaticFS.ReadFile("ui_static/team.css")
	if err != nil {
		t.Fatal(err)
	}
	if m := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`).Find(css); m != nil {
		t.Fatalf("team.css has a literal colour %q: use the theme tokens", m)
	}
	app, _ := uiStaticFS.ReadFile("ui_static/app.js")
	if !strings.Contains(string(app), "name: 'teammates'") {
		t.Fatal("app.js has no #/team route")
	}
}
