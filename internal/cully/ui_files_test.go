package cully

import (
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func uiFilesGet(t *testing.T, base, repo, q string) (int, []uiFileHit) {
	t.Helper()
	u := base + "/api/files?repo=" + url.QueryEscape(repo) + "&q=" + url.QueryEscape(q)
	res := uiDo(t, "GET", u, nil, uiAuthed)
	var body struct {
		Files []uiFileHit `json:"files"`
	}
	_ = json.NewDecoder(res.Body).Decode(&body)
	return res.StatusCode, body.Files
}

func TestFilesEndpoint(t *testing.T) {
	srv, _, repo := uiTestServer(t, false)
	for name, body := range map[string]string{
		"main.go": "x", "docs/guide ü.md": "x", "src/deep/handler.go": "x", ".gitignore": "ignored.log\n", "ignored.log": "x", "untracked new.txt": "x",
	} {
		p := filepath.Join(repo, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("git", "-C", repo, "add", "main.go", "docs", ".gitignore").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	code, hits := uiFilesGet(t, srv.URL, repo, "hand")
	if code != 200 || len(hits) == 0 || hits[0].Path != "src/deep/handler.go" {
		t.Fatalf("fuzzy: %d %v", code, hits)
	}
	_, hits = uiFilesGet(t, srv.URL, repo, "")
	got := map[string]bool{}
	for _, h := range hits {
		got[h.Path] = true
	}
	for _, want := range []string{"main.go", "docs/guide ü.md", "untracked new.txt", "src/deep/", "docs/"} {
		if !got[want] {
			t.Errorf("missing %q in %v", want, hits)
		}
	}
	if got["ignored.log"] {
		t.Error("ignored file listed")
	}
	if _, hits = uiFilesGet(t, srv.URL, repo, "zzzqqq"); len(hits) != 0 {
		t.Errorf("no-match returned %v", hits)
	}
}

func TestFilesEndpointHostile(t *testing.T) {
	srv, _, repo := uiTestServer(t, false)
	for _, bad := range []string{"/etc", "../../etc", repo + "/..", "/", "nope\x00"} {
		if code, hits := uiFilesGet(t, srv.URL, bad, "x"); code == 200 || len(hits) != 0 {
			t.Errorf("repo %q: %d %v", bad, code, hits)
		}
	}
	for _, q := range []string{"../../etc/passwd", "..", "\x00", "a\nb", strings.Repeat("a", 5000), "$(touch /tmp/pwn-ui-files)", "-c core.pager=x"} {
		code, hits := uiFilesGet(t, srv.URL, repo, q)
		if code == 200 {
			for _, h := range hits {
				if !uiSafeRelPath(strings.TrimSuffix(h.Path, "/")) {
					t.Errorf("unsafe hit %q for %q", h.Path, q)
				}
			}
		}
	}
	if _, err := os.Stat("/tmp/pwn-ui-files"); err == nil {
		t.Fatal("query was executed")
	}
	if res := uiDo(t, "GET", srv.URL+"/api/files?repo="+url.QueryEscape(repo), nil, nil); res.StatusCode != 401 {
		t.Fatalf("no token: %d", res.StatusCode)
	}
}

func TestFilesHostileConfigDoesNotRun(t *testing.T) {
	srv, _, repo := uiTestServer(t, false)
	marker := filepath.Join(t.TempDir(), "ran")
	hook := filepath.Join(t.TempDir(), "mon.sh")
	_ = os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755)
	for _, kv := range [][2]string{{"core.fsmonitor", hook}, {"core.hooksPath", filepath.Dir(hook)}} {
		_ = exec.Command("git", "-C", repo, "config", kv[0], kv[1]).Run()
	}
	_ = os.WriteFile(filepath.Join(repo, "a.txt"), []byte("x"), 0o644)
	uiFilesMu.Lock()
	uiFilesCache = map[string]uiFileList{}
	uiFilesMu.Unlock()
	if code, hits := uiFilesGet(t, srv.URL, repo, "a"); code != 200 || len(hits) == 0 {
		t.Fatalf("%d %v", code, hits)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("configured command ran")
	}
}

func TestUISafeRelPath(t *testing.T) {
	for p, want := range map[string]bool{"a/b.go": true, "ü ö/x": true, "": false, "/abs": false, "../x": false, "a/../b": false, "a//b": false, "a\x01b": false, "a\\b": false, "a/./b": false} {
		if uiSafeRelPath(p) != want {
			t.Errorf("%q want %v", p, want)
		}
	}
}
