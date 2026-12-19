package cully

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Every "#/name" address written in the page must start with a segment parseHash in app.js handles.
// A link to "#/prefs" (the route's name, not its address) once opened the not-found page.
func TestUIHashLinksHaveRoutes(t *testing.T) {
	app, err := os.ReadFile("ui_static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	handled := map[string]bool{}
	for _, m := range regexp.MustCompile(`p\[0\] === '([a-z-]+)'`).FindAllStringSubmatch(string(app), -1) {
		handled[m[1]] = true
	}
	if !handled["preferences"] || !handled["task"] {
		t.Fatalf("could not read the routes from parseHash: %v", handled)
	}
	delete(handled, "prefs") // only a safety-net redirect: the page itself must not link to it
	link := regexp.MustCompile(`#/([a-z][a-z-]*)`)
	files, _ := filepath.Glob("ui_static/*.js")
	html, _ := filepath.Glob("ui_static/*.html")
	files = append(files, html...)
	var bad []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range link.FindAllStringSubmatch(string(b), -1) {
			if !handled[m[1]] {
				bad = append(bad, f+": #/"+m[1])
			}
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Fatalf("addresses with no route in parseHash:\n%v", bad)
	}
}

// Local mode has no Cully MCP sign-in: the task header must not show the yellow "needs sign-in" chip there.
func TestTaskHeaderHidesMCPSignInInLocalMode(t *testing.T) {
	js, err := uiStaticFS.ReadFile("ui_static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(js), "memoryMode() === 'mcp' && (a.mcp || []).some((m) => m.name === 'cully' && needsAuthStatus(m.status))") {
		t.Fatal("the task header shows the Cully MCP sign-in chip without checking the memory mode")
	}
}

// A tool row's running, done or failed state and its output must be readable without colour, and the output
// is labelled as tool output rather than the agent's or the user's words.
func TestUIToolRowsStateAsText(t *testing.T) {
	js, err := uiStaticFS.ReadFile("ui_static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"' (running)'", "' (failed)' : ' (done)'", "'Tool output, failed: '"} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("app.js tool rows lack the text state %s", want)
		}
	}
}
