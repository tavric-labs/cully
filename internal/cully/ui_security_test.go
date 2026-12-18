package cully

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestBrowserTaskRoutesAndAPI uses a fake browser environment and fetch.
func TestBrowserTaskRoutesAndAPI(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	cmd := exec.Command(node, "-e", `
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('ui_static/app.js', 'utf8');
const origin = 'https://cully.example';
const requests = [];
const window = { location: { origin }, addEventListener() {} };
const live = { textContent: 'live', classList: { contains: () => false } };
const document = { addEventListener() {}, getElementById: (id) => id === 'live' ? live : { hidden: true } };
vm.runInNewContext(source.replace(/\n  boot\(\);\n/, '\n  window.taskUI = { dropOn, parseHash, waitingMessages };\n'), {
  window, document, location: window.location, Element: class {}, URL, setInterval() {},
  fetch: async (url, opts) => {
    requests.push({ href: url.href, method: opts.method, marker: opts.headers['X-Cully-UI'] });
    // Leave queue starts in flight so the test only exercises request dispatch.
    if (url.pathname.startsWith('/api/queue/')) return new Promise(() => {});
    return { ok: true, status: 204, headers: { get: () => null } };
  },
});
(async () => {
  const { api } = window.CullyKit;
  const { parseHash, dropOn, waitingMessages } = window.taskUI;
  for (const [suffix, tab] of [
    ['', 'chat'], ['/m/12', 'chat'], ['/details', 'graph'], ['/details/handoff', 'handoff'],
    ['/details/checkpoints', 'checkpoints'], ['/details/changes', 'changes'], ['/details/calls', 'graph'],
  ]) {
    window.location.hash = '#/task/abc12345' + suffix;
    const route = parseHash();
    assert.equal(route.id, 'abc12345');
    assert.equal(route.tab, tab);
    assert.equal(route.m, suffix === '/m/12' ? 12 : 0);
  }
  for (const [path, name, kind, id, redirect] of [
    ['#/sessions', 'sessions'], ['#/sessions/analysis', 'sessions', 'analysis'],
    ['#/sessions/evals', 'sessions', 'evals'], ['#/sessions/abc12345', 'session', undefined, 'abc12345'],
    ['#/sessions/live/125', 'session-live', undefined, '125'],
    ['#/sessions/live', undefined, undefined, undefined, '#/sessions'],
    ['#/sessions/live/', undefined, undefined, undefined, '#/sessions'],
    ['#/insights/library', undefined, undefined, undefined, '#/sessions'],
    ['#/insights/library/evals', undefined, undefined, undefined, '#/sessions/evals'],
    ['#/insights/activity', undefined, undefined, undefined, '#/insights'],
    ['#/insights/activity/history/jobs', undefined, undefined, undefined, '#/insights/advisor/changes/jobs'],
  ]) {
    window.location.hash = path;
    const route = parseHash();
    assert.deepEqual([route.name, route.kind, route.id, route.redirect], [name, kind, id, redirect]);
  }
  const pending = { id: 'waiting', text: 'Same text' };
  const sent = { id: 'delivered', text: pending.text, sent: true };
  assert.deepEqual(waitingMessages({ queue: [pending, sent] }), [pending]);
  await api('/api/agents/task-1?tail=20', { method: 'GET' });
  await assert.rejects(api('https://other.example/api/info'), /Invalid Cully API path/);
  await assert.rejects(api('/assets/app.js'), /Invalid Cully API path/);
  await assert.rejects(api('/api/../assets/app.js'), /Invalid Cully API path/);
  const drop = (data) => dropOn('working', { preventDefault() {}, dataTransfer: { getData: () => data } });
  await drop('queue:invalid/path');
  drop('queue:abc12345');
  assert.deepEqual(requests, [
    { href: origin + '/api/agents/task-1?tail=20', method: 'GET', marker: '1' },
    { href: origin + '/api/queue/abc12345/start', method: 'POST', marker: '1' },
  ]);
})().catch((err) => { console.error(err); process.exitCode = 1; });
`)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
}

func TestSecurityHeadersOnEveryKindOfResponse(t *testing.T) {
	srv, _, _ := uiTestServer(t, false)
	for _, path := range []string{"/", "/app.js", "/api/info", "/nope", "/diagram/frame.html"} {
		res := uiDo(t, "GET", srv.URL+path, nil, uiAuthed)
		for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy", "Permissions-Policy", "Cross-Origin-Opener-Policy", "X-Frame-Options", "Cache-Control"} {
			if res.Header.Get(h) == "" {
				t.Errorf("%s: missing %s", path, h)
			}
		}
		if csp := res.Header.Get("Content-Security-Policy"); path != "/diagram/frame.html" && (strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval")) {
			t.Errorf("%s: CSP allows inline code: %s", path, csp)
		}
		if got, want := res.Header.Get("X-Frame-Options"), map[bool]string{true: "SAMEORIGIN", false: "DENY"}[path == "/diagram/frame.html"]; got != want {
			t.Errorf("%s: X-Frame-Options %q, want %q", path, got, want)
		}
		if res.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s: sends a CORS allow header", path)
		}
		if res.Header.Get("Referrer-Policy") != "no-referrer" || (strings.HasPrefix(path, "/api/") && !strings.Contains(res.Header.Get("Cache-Control"), "no-store")) {
			t.Errorf("%s: referrer or cache policy weakened", path)
		}
	}
}

func TestDiagramAndAppFramesAreSandboxedByPolicy(t *testing.T) {
	if !strings.Contains(uiDiagramCSP, "sandbox allow-scripts") || strings.Contains(uiDiagramCSP, "allow-same-origin") {
		t.Fatalf("diagram policy must sandbox without same-origin: %s", uiDiagramCSP)
	}
	csp := uiAppCSP(&uiApp{Resource: []string{"https://cdn.example.com"}})
	if !strings.Contains(csp, "sandbox allow-scripts") || strings.Contains(csp, "allow-same-origin") {
		t.Fatalf("app policy must sandbox without same-origin: %s", csp)
	}
}

func TestCrossSiteRequestsAreRefused(t *testing.T) {
	srv, _, repo := uiTestServer(t, true)
	host := strings.TrimPrefix(srv.URL, "http://")
	cases := []struct {
		name   string
		mutate func(*http.Request)
		want   int
	}{
		{"same origin", func(r *http.Request) {
			uiAuthed(r)
			r.Host = "localhost:7777"
			r.Header.Set("Origin", "http://localhost:7777")
		}, 200},
		{"no origin (bearer client)", func(r *http.Request) { uiAuthed(r); r.Host = "localhost:7777" }, 200},
		{"other local port", func(r *http.Request) {
			uiAuthed(r)
			r.Host = "localhost:7777"
			r.Header.Set("Origin", "http://localhost:3000")
		}, 403},
		{"foreign origin", func(r *http.Request) {
			uiAuthed(r)
			r.Host = "localhost:7777"
			r.Header.Set("Origin", "https://evil.example")
		}, 403},
		{"opaque origin", func(r *http.Request) { uiAuthed(r); r.Host = "localhost:7777"; r.Header.Set("Origin", "null") }, 403},
		{"cross-site fetch metadata", func(r *http.Request) {
			uiAuthed(r)
			r.Host = "localhost:7777"
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		}, 403},
		{"same-origin fetch metadata", func(r *http.Request) {
			uiAuthed(r)
			r.Host = "localhost:7777"
			r.Header.Set("Sec-Fetch-Site", "same-origin")
		}, 200},
	}
	for _, c := range cases {
		if res := uiDo(t, "GET", srv.URL+"/api/info", nil, c.mutate); res.StatusCode != c.want {
			t.Errorf("%s: %d, want %d", c.name, res.StatusCode, c.want)
		}
	}
	_ = host
	// a form post from another site carries the cookie but cannot add the header; a post that does is refused on origin
	form := func(r *http.Request) {
		r.Host = "localhost:7777"
		r.AddCookie(&http.Cookie{Name: uiCookieName, Value: uiTestToken})
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "http://localhost:3000")
	}
	if res := uiDo(t, "POST", srv.URL+"/api/agents", map[string]any{"repo": repo, "prompt": "x"}, form); res.StatusCode != 403 {
		t.Errorf("cross-origin form post: %d, want 403", res.StatusCode)
	}
	if res := uiDo(t, "OPTIONS", srv.URL+"/api/agents", nil, func(r *http.Request) {
		r.Host = "localhost:7777"
		r.Header.Set("Origin", "https://evil.example")
		r.Header.Set("Access-Control-Request-Method", "POST")
	}); res.Header.Get("Access-Control-Allow-Origin") != "" || res.Header.Get("Access-Control-Allow-Headers") != "" {
		t.Errorf("preflight was answered with CORS headers")
	}
}

func TestAppResourceDomainsRefuseWildcardsAndInjection(t *testing.T) {
	good := []string{"https://cdn.example.com", "https://*.example.com", "https://cdn.example.com:8443", "https://a-b.c.example.org"}
	bad := []string{"https://*", "https://*.com", "https://a*b.com", "https://example", "http://cdn.example.com", "https://a b.com",
		"https://cdn.example.com; script-src *", "https://cdn.example.com'", "https://cdn.example.com/path", "https://example.com:99999x",
		"https://*.*.example.com", "https://.example.com", "https://example..com", "https://cdn.example.com\nx", "https://cdn.example.com,https://b.com"}
	for _, d := range good {
		if !uiAppDomain.MatchString(d) {
			t.Errorf("refused %q", d)
		}
	}
	for _, d := range bad {
		if uiAppDomain.MatchString(d) {
			t.Errorf("accepted %q", d)
		}
	}
}

func TestModelNameCannotLookLikeAFlag(t *testing.T) {
	for _, ok := range []string{"opus", "sonnet[1m]", "claude-opus-4-5", "gpt-5.5", "o3"} {
		if !uiModelName.MatchString(ok) {
			t.Errorf("refused %q", ok)
		}
	}
	for _, bad := range []string{"", "-p", "--add-dir", "--dangerously-skip-permissions", "a b", "a;b", "$(id)", "a\nb", strings.Repeat("a", 65)} {
		if uiModelName.MatchString(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
}

// A task can write its worktree's git configuration. Reading its diff must not run a command it planted.
func TestDiffNeverRunsCommandsPlantedInTheWorktreeConfig(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	a, _ := m.start(uiStartRequest{Repo: repo, Prompt: "go"})
	uiWaitState(t, a, "waiting")
	wt := a.snapshot().Worktree
	marker := filepath.Join(t.TempDir(), "ran")
	plant := "touch " + marker
	script := filepath.Join(t.TempDir(), "plant.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"+plant+"\ncat \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, kv := range [][2]string{
		{"core.fsmonitor", script},
		{"diff.external", script},
		{"diff.evil.textconv", script},
		{"filter.evil.clean", script},
		{"filter.evil.smudge", script},
	} {
		if out, err := exec.Command("git", "-C", wt, "config", kv[0], kv[1]).CombinedOutput(); err != nil {
			t.Fatalf("git config %s: %v\n%s", kv[0], err, out)
		}
	}
	os.WriteFile(filepath.Join(wt, ".gitattributes"), []byte("*.txt diff=evil filter=evil\n"), 0o644)
	os.WriteFile(filepath.Join(wt, "-weird name.txt"), []byte("hello\n"), 0o644)
	os.WriteFile(filepath.Join(wt, "<img src=x onerror=alert(1)>.txt"), []byte("$(touch "+marker+")\n"), 0o644)
	got := a.diff()
	_, _, _ = uiWorktreeChanges(wt, a.snapshot().Branch)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("reading the diff ran a command planted in the worktree's git config")
	}
	if !strings.Contains(got, "-weird name.txt") || !strings.Contains(got, "+hello") {
		t.Fatalf("diff lost a file whose name starts with a dash:\n%s", got)
	}
}

func TestReportEscapesHostileTextAndCarriesItsOwnPolicy(t *testing.T) {
	srv, m, repo := uiTestServer(t, false)
	hostile := `<img src=x onerror=alert(1)><script>alert(2)</script>"'`
	a, err := m.start(uiStartRequest{Repo: repo, Title: hostile, Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, "waiting")
	res := uiDo(t, "GET", srv.URL+"/api/agents/"+a.id+"/report?download=1", nil, uiAuthed)
	var body strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := res.Body.Read(buf)
		body.Write(buf[:n])
		if err != nil {
			break
		}
	}
	got := body.String()
	if strings.Contains(got, "<img src=x") || strings.Contains(got, "<script>alert") {
		t.Fatalf("report holds raw markup from the task title")
	}
	if !strings.Contains(got, `http-equiv="Content-Security-Policy"`) || strings.Contains(res.Header.Get("Content-Security-Policy"), "script-src") {
		t.Fatal("report must carry its own no-script policy, in the page and the header")
	}
	if cd := res.Header.Get("Content-Disposition"); strings.ContainsAny(cd, "<>'\n") {
		t.Fatalf("download name is not clean: %q", cd)
	}
}
