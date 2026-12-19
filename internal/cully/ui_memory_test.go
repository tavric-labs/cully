package cully

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/store/sqlite"
)

// memoryFixture serves the UI with a real embedded memory service on a temporary memory.db, owned by "tester".
func memoryFixture(t *testing.T) (url string, svc memory.Service) {
	t.Helper()
	t.Setenv("USER", "tester")
	srv, _, _ := uiTestServer(t, false)
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	svc = memory.Service{Store: store}
	setEmbeddedService(&svc)
	t.Cleanup(func() { setEmbeddedService(nil); _ = store.Close() })
	return srv.URL, svc
}

func memCapture(t *testing.T, svc memory.Service, owner, key, project, summary string) memory.Entry {
	t.Helper()
	res, err := svc.Execute(context.Background(), owner, memory.Request{Operation: "capture", Capture: &memory.CaptureInput{Project: project,
		LogInput: memory.LogInput{Summary: summary, Assistant: "claude", EntryType: "work", Key: key, Area: "sessions"}}})
	if err != nil {
		t.Fatal(err)
	}
	return *res.Entry
}

func memCall(t *testing.T, method, url string, body any, out any) int {
	t.Helper()
	res := uiDo(t, method, url, body, uiAuthed)
	b, _ := io.ReadAll(res.Body)
	if out != nil && res.StatusCode == 200 {
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("%s %s: %v: %s", method, url, err, b)
		}
	}
	return res.StatusCode
}

func TestMemoryPageListsFiltersAndScopesToTheOwner(t *testing.T) {
	url, svc := memoryFixture(t)
	memCapture(t, svc, "tester", "session/a", "alpha", "Fixed the login redirect")
	memCapture(t, svc, "tester", "task/b", "beta", "Wrote the billing report")
	memCapture(t, svc, "someone-else", "session/z", "alpha", "Another person's private note about login")

	var all memory.BrowseResult
	if c := memCall(t, "GET", url+"/api/memory/records", nil, &all); c != 200 || all.Total != 2 || all.All != 2 {
		t.Fatalf("list: %d %+v", c, all)
	}
	var byProject, byText, none memory.BrowseResult
	memCall(t, "GET", url+"/api/memory/records?project=alpha", nil, &byProject)
	memCall(t, "GET", url+"/api/memory/records?q=login", nil, &byText)
	memCall(t, "GET", url+"/api/memory/records?q=nothing-matches-this", nil, &none)
	if byProject.Total != 1 || byProject.Entries[0].Key != "session/a" {
		t.Fatalf("project filter: %+v", byProject)
	}
	if byText.Total != 1 || strings.Contains(byText.Entries[0].Summary, "private") {
		t.Fatalf("text search leaked or missed: %+v", byText)
	}
	if none.Total != 0 || len(none.Entries) != 0 || none.All != 2 {
		t.Fatalf("empty search: %+v", none)
	}
	if len(all.Facets.Projects) != 2 || len(all.Facets.Areas) != 1 {
		t.Fatalf("facets leak or miss: %+v", all.Facets)
	}
	// another owner's record is invisible by id, for every operation
	other := memCapture(t, svc, "someone-else", "session/y", "alpha", "Hidden")
	for _, c := range []struct{ method, path string }{{"GET", ""}, {"POST", ""}, {"POST", "/pin"}, {"DELETE", ""}} {
		if code := memCall(t, c.method, url+"/api/memory/records/"+other.ID+c.path, map[string]any{"summary": "x", "pinned": true}, nil); code != 404 {
			t.Fatalf("%s %s on another owner's record: %d", c.method, c.path, code)
		}
	}
	if got, _ := svc.Browse(context.Background(), "someone-else", memory.BrowseQuery{}); got.Total != 2 {
		t.Fatalf("the other owner lost or changed records: %+v", got)
	}
}

func TestMemoryPageHandEditLocksAgainstCaptureAndKeepsHistory(t *testing.T) {
	url, svc := memoryFixture(t)
	e := memCapture(t, svc, "tester", "session/a", "alpha", "Original summary")
	var edited memory.Entry
	if c := memCall(t, "POST", url+"/api/memory/records/"+e.ID, map[string]any{"summary": "My corrected summary", "learning": "Check the cache"}, &edited); c != 200 {
		t.Fatalf("edit: %d", c)
	}
	if edited.Source != "user" || edited.Rev != 2 || edited.Summary != "My corrected summary" {
		t.Fatalf("edit not marked as the user's: %+v", edited)
	}
	// capture of the same key with new text must not overwrite
	res, err := svc.Execute(context.Background(), "tester", memory.Request{Operation: "capture", Capture: &memory.CaptureInput{Project: "alpha",
		LogInput: memory.LogInput{Summary: "Capture wants this instead", Assistant: "claude", EntryType: "work", Key: "session/a"}}})
	if err != nil || res.Outcome != memory.CaptureLocked || res.Entry.Summary != "My corrected summary" {
		t.Fatalf("capture overwrote a hand edit: %v %+v", err, res)
	}
	var rec struct {
		Entry     memory.Entry      `json:"entry"`
		Revisions []memory.Revision `json:"revisions"`
	}
	if c := memCall(t, "GET", url+"/api/memory/records/"+e.ID, nil, &rec); c != 200 || len(rec.Revisions) != 2 || rec.Revisions[0].Source != "user" || rec.Revisions[1].Summary != "Original summary" {
		t.Fatalf("history: %d %+v", c, rec.Revisions)
	}
	// text that looks like a secret is refused
	if c := memCall(t, "POST", url+"/api/memory/records/"+e.ID, map[string]any{"summary": "key ghp_abcdefghijklmnopqrstuvwxyz0123456789"}, nil); c != 400 {
		t.Fatalf("secret accepted: %d", c)
	}
	if c := memCall(t, "POST", url+"/api/memory/records/"+e.ID, map[string]any{}, nil); c != 400 {
		t.Fatalf("empty edit: %d", c)
	}
}

func TestMemoryPagePinProtectsAndUnpinReleases(t *testing.T) {
	url, svc := memoryFixture(t)
	e := memCapture(t, svc, "tester", "session/a", "alpha", "Original")
	var pinned memory.Entry
	if c := memCall(t, "POST", url+"/api/memory/records/"+e.ID+"/pin", map[string]any{"pinned": true}, &pinned); c != 200 || !pinned.Locked || pinned.Rev != e.Rev {
		t.Fatalf("pin: %d %+v", c, pinned)
	}
	capture := func(s string) string {
		res, err := svc.Execute(context.Background(), "tester", memory.Request{Operation: "capture", Capture: &memory.CaptureInput{Project: "alpha",
			LogInput: memory.LogInput{Summary: s, Assistant: "claude", EntryType: "work", Key: "session/a"}}})
		if err != nil {
			t.Fatal(err)
		}
		return res.Outcome
	}
	if got := capture("changed source"); got != memory.CaptureLocked {
		t.Fatalf("pinned record was %s", got)
	}
	var list memory.BrowseResult
	memCall(t, "GET", url+"/api/memory/records?pinned=yes", nil, &list)
	if list.Total != 1 {
		t.Fatalf("pinned filter: %+v", list)
	}
	memCall(t, "POST", url+"/api/memory/records/"+e.ID+"/pin", map[string]any{"pinned": false}, &pinned)
	if got := capture("changed source"); got != memory.CaptureUpdated {
		t.Fatalf("unpinned record was %s", got)
	}
}

func TestMemoryPageDeleteForgetAndExport(t *testing.T) {
	url, svc := memoryFixture(t)
	a := memCapture(t, svc, "tester", "session/a", "alpha", "One")
	memCapture(t, svc, "tester", "session/b", "alpha", "Two")
	memCapture(t, svc, "tester", "task/c", "beta", "Three")
	memCapture(t, svc, "someone-else", "session/d", "alpha", "Not mine")

	var exp struct {
		Records []struct {
			ID        string            `json:"id"`
			Revisions []memory.Revision `json:"revisions"`
		} `json:"records"`
	}
	if c := memCall(t, "GET", url+"/api/memory/export", nil, &exp); c != 200 || len(exp.Records) != 3 || len(exp.Records[0].Revisions) != 1 {
		t.Fatalf("export: %d %+v", c, exp)
	}
	var del map[string]int
	if c := memCall(t, "DELETE", url+"/api/memory/records/"+a.ID, nil, &del); c != 200 || del["deleted"] != 1 {
		t.Fatalf("delete: %d %v", c, del)
	}
	if c := memCall(t, "DELETE", url+"/api/memory/records/"+a.ID, nil, nil); c != 404 {
		t.Fatalf("second delete: %d", c)
	}
	var forget map[string]int
	if c := memCall(t, "POST", url+"/api/memory/forget", map[string]any{"project": "alpha"}, &forget); c != 200 || forget["deleted"] != 1 {
		t.Fatalf("forget: %d %v (only the owner's remaining alpha record goes)", c, forget)
	}
	if got, _ := svc.Browse(context.Background(), "someone-else", memory.BrowseQuery{}); got.Total != 1 {
		t.Fatal("forget crossed to another owner")
	}
	if c := memCall(t, "POST", url+"/api/memory/forget", map[string]any{}, nil); c != 400 {
		t.Fatalf("forget with no target: %d", c)
	}
	if c := memCall(t, "POST", url+"/api/memory/forget", map[string]any{"project": "a", "session_ref": "b"}, nil); c != 400 {
		t.Fatalf("forget with two targets: %d", c)
	}
	var left memory.BrowseResult
	memCall(t, "GET", url+"/api/memory/records", nil, &left)
	if left.Total != 1 || left.Entries[0].Key != "task/c" {
		t.Fatalf("left: %+v", left)
	}
}

func TestMemoryPageSaysPlainlyWhenHostedAndNeverFakesData(t *testing.T) {
	t.Setenv("USER", "tester")
	srv, _, _ := uiTestServer(t, false)
	setEmbeddedService(nil)
	var info map[string]any
	if c := memCall(t, "GET", srv.URL+"/api/memory", nil, &info); c != 200 || info["mode"] != "mcp" || info["browsable"] != false || !strings.Contains(info["notice"].(string), "not") {
		t.Fatalf("info: %d %v", c, info)
	}
	if _, ok := info["capture"]; !ok {
		t.Fatal("capture settings must still be offered")
	}
	for _, p := range []string{"/api/memory/records", "/api/memory/export", "/api/memory/records/11111111-1111-4111-8111-111111111111"} {
		res := uiDo(t, "GET", srv.URL+p, nil, uiAuthed)
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != http.StatusNotImplemented || !strings.Contains(string(b), "MCP mode") {
			t.Fatalf("%s: %d %s", p, res.StatusCode, b)
		}
	}
	if c := memCall(t, "POST", srv.URL+"/api/memory/forget", map[string]any{"project": "x"}, nil); c != http.StatusNotImplemented {
		t.Fatalf("forget while hosted: %d", c)
	}
}

func TestMemoryPageInfoNamesTheModeAndFile(t *testing.T) {
	url, _ := memoryFixture(t)
	var info map[string]any
	if c := memCall(t, "GET", url+"/api/memory", nil, &info); c != 200 || info["mode"] != "local" || info["browsable"] != true || !strings.HasSuffix(info["file"].(string), "memory.db") || !strings.HasSuffix(info["configFile"].(string), "cully.db") {
		t.Fatalf("info: %d %v", c, info)
	}
}

func TestMemoryPageRequiresSignIn(t *testing.T) {
	url, _ := memoryFixture(t)
	for _, p := range []string{"/api/memory", "/api/memory/records", "/api/memory/export"} {
		if res := uiDo(t, "GET", url+p, nil, nil); res.StatusCode != 401 {
			t.Fatalf("%s without sign-in: %d", p, res.StatusCode)
		}
	}
	if res := uiDo(t, "DELETE", url+"/api/memory/records/11111111-1111-4111-8111-111111111111", nil, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+uiTestToken) }); res.StatusCode != 403 {
		t.Fatalf("delete without the UI header: %d", res.StatusCode)
	}
}

func TestMemoryPageAssetsAreWiredAndFollowTheRules(t *testing.T) {
	html, _ := uiStaticFS.ReadFile("ui_static/index.html")
	for _, want := range []string{`href="/memory.css"`, `src="/memory.js"`, `id="panel"`} {
		if !strings.Contains(string(html), want) {
			t.Fatalf("index.html lacks %q", want)
		}
	}
	if strings.Contains(string(html), `href="#/memory"`) || strings.Contains(string(html), `id="view-memory"`) {
		t.Fatal("Memory is an Insights panel now; index.html must not keep its own nav item or view")
	}
	js, _ := uiStaticFS.ReadFile("ui_static/memory.js")
	for _, banned := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function", " · ", ".style.cssText", "setAttribute('style'"} {
		if strings.Contains(string(js), banned) {
			t.Fatalf("memory.js uses %s", banned)
		}
	}
	css, _ := uiStaticFS.ReadFile("ui_static/memory.css")
	if m := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|rgba?\(|hsla?\(`).FindString(strings.ReplaceAll(string(css), "#view-", "")); m != "" {
		t.Fatalf("memory.css has a literal colour %q: use the theme tokens", m)
	}
	app, _ := uiStaticFS.ReadFile("ui_static/app.js")
	if !strings.Contains(string(app), "'#/insights/memory'") || !strings.Contains(string(app), "CullyMemory.page") {
		t.Fatal("app.js has no #/memory route")
	}
}

func TestUIPublicURLDropsCredentials(t *testing.T) {
	got := uiPublicURL("https://user:pw@host.example/mcp?token=abc#x")
	if got != "https://host.example/mcp" {
		t.Fatalf("got %q", got)
	}
	if uiPublicURL("not a url") != "" {
		t.Fatal("a non-URL must give nothing")
	}
}
