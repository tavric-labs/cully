package cully

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRedactorRulesRemoveSecretsAndCount(t *testing.T) {
	r := newUIRedactor(nil)
	in := "curl -H 'Authorization: Bearer abcdefghijklmnop1234' https://u:hunter22@host/x\nexport API_TOKEN=abc123xyz\nkey sk-abcdefghijklmnopqrstuv and ghp_abcdefghijklmnopqrstuvwxyz1234 password=swordfish1\n-----BEGIN RSA PRIVATE KEY-----\nMIIB\n-----END RSA PRIVATE KEY-----\nplain text stays"
	out := r.clean(in)
	for _, bad := range []string{"abcdefghijklmnop1234", "hunter22", "abc123xyz", "sk-abcdefghijklmnopqrstuv", "ghp_abc", "swordfish1", "MIIB"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q survived: %s", bad, out)
		}
	}
	if !strings.Contains(out, "plain text stays") || !strings.Contains(out, "API_TOKEN=[redacted]") {
		t.Errorf("over-redacted or lost the name: %s", out)
	}
	if r.total() < 6 || len(r.report()) < 5 {
		t.Errorf("counts = %v", r.counts)
	}
	if got := newUIRedactor(nil).clean("nothing secret here, token budget is large"); got != "nothing secret here, token budget is large" {
		t.Errorf("prose changed: %q", got)
	}
}

func TestTranscriptTurnsToolsFilesAndMissingTimes(t *testing.T) {
	a := &uiAgent{tokens: &uiTokenPool{}, notify: make(chan struct{}), worktree: "/w/tree", req: uiStartRequest{Prompt: "fix it"}}
	t0 := time.Now().Add(-time.Minute)
	a.add(uiEvent{Kind: "user", Text: "first ask", Time: t0})
	a.add(uiEvent{Kind: "tool", Tool: "Edit", Text: "/w/tree/a.go", Time: t0.Add(5 * time.Second)})
	a.add(uiEvent{Kind: "tool_result", Failed: true, Time: t0.Add(6 * time.Second)})
	a.add(uiEvent{Kind: "text", Text: "done, token=supersecret99\nsecond line", Time: t0.Add(30 * time.Second)})
	a.add(uiEvent{Kind: "result", Time: t0.Add(31 * time.Second)})
	a.add(uiEvent{Kind: "user", Text: "second ask"})
	a.add(uiEvent{Kind: "tool", Tool: "Bash", Text: "ls"})
	tr := a.transcript()
	if len(tr.Turns) != 2 {
		t.Fatalf("turns = %+v", tr.Turns)
	}
	t1, t2 := tr.Turns[0], tr.Turns[1]
	if t1.ToolN != 1 || t1.Failed != 1 || t1.Status != "done" || len(t1.Files) != 1 || t1.Files[0] != "a.go" || t1.Duration == "" {
		t.Errorf("turn 1 = %+v", t1)
	}
	if t2.Status != "running" || t2.ToolN != 1 {
		t.Errorf("turn 2 = %+v", t2)
	}
	if strings.Contains(tr.Markdown, "supersecret99") || tr.Redacted == 0 {
		t.Errorf("secret kept or not counted (%d): %s", tr.Redacted, tr.Markdown)
	}
	for _, want := range []string{"### 1. first ask", "Bash x1", "Files edited: a.go", "Status: done"} {
		if !strings.Contains(tr.Markdown, want) {
			t.Errorf("markdown lacks %q:\n%s", want, tr.Markdown)
		}
	}
}

func TestTranscriptEndpointsAndHTMLReportKeepSecretsOut(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	a, err := m.start(uiStartRequest{Repo: repo, Title: "Share me", Prompt: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, "waiting")
	a.add(uiEvent{Kind: "text", Text: "Authorization: Bearer zzzzzzzzzzzzzzzzzzzz <script>x</script>"})
	s := &uiServer{m: m}
	req := httptest.NewRequest("GET", "/api/agents/"+a.id+"/transcript", nil)
	req.SetPathValue("id", a.id)
	rec := httptest.NewRecorder()
	s.transcriptGet(rec, req)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "zzzzzzzzzzzzzzzzzzzz") || !strings.Contains(rec.Body.String(), `"redactions"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest("GET", "/api/agents/"+a.id+"/report?transcript=1", nil)
	req.SetPathValue("id", a.id)
	rec = httptest.NewRecorder()
	s.reportGet(rec, req)
	body := rec.Body.String()
	if !strings.Contains(body, "Conversation,") || strings.Contains(body, "zzzzzzzzzzzzzzzzzzzz") || strings.Contains(body, "<script>x") || strings.Contains(body, repo) {
		t.Fatalf("report: %s", body)
	}
}

// Both redactors must catch the same corpus: the transcript redactor and the call-parameter text pass share one rule set.
func TestRedactorsShareCorpus(t *testing.T) {
	cases := []struct{ in, secret string }{
		{"key sk-proj-abcdefghijklmnopqrstuvwx1234", "abcdefghijklmnopqrstuvwx1234"},
		{"aws_secret_access_key = wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "wJalrXUtnFEMI"},
		{"api_token=abcdef1234567890", "abcdef1234567890"},
		{`password: "correct horse battery staple"`, "staple"},
		{`password: "correct horse battery staple"`, "horse"},
		{`{"client_secret": "s3cr3tvalue99"}`, "s3cr3tvalue99"},
		{`curl -u admin:hunter2hunter2 https://x`, "hunter2hunter2"},
		{"postgres://user:p4ssw0rd@db.example.com/app", "p4ssw0rd"},
		{"password=abc", "abc"},
		{"db_password=hunter2hunter2", "hunter2hunter2"},
		{"client_secret: s3cr3tvalue99", "s3cr3tvalue99"},
		{"Cookie: session=abcdef1234567890abcdef", "abcdef1234567890abcdef"},
		{"Set-Cookie: sid=abcdef1234567890abcdef; HttpOnly", "abcdef1234567890abcdef"},
		{"x-api-key: abcdef123456", "abcdef123456"},
		{"//registry.npmjs.org/:_authToken=npm_abcdefghijklmnopqrstuvwxyz0123456789", "abcdefghijklmnopqrstuvwxyz0123456789"},
		{"sk_" + "live_abcdefghijklmnopqrstuvwx", "abcdefghijklmnopqrstuvwx"},
		{"https://hooks.slack.com/services/T000/B000/XXXXXXXXXXXXXXXXXXXX", "XXXXXXXXXXXXXXXXXXXX"},
		{"id GOCSPX-abcdefghijklmn", "abcdefghijklmn"},
		{"Bearer abcdefgh", "abcdefgh"},
		{"credential=hunter2hunter2", "hunter2hunter2"},
	}
	for _, c := range cases {
		if out := newUIRedactor(nil).clean(c.in); strings.Contains(out, c.secret) {
			t.Errorf("transcript redactor leaked %q: %s", c.secret, out)
		}
		if out := uiRedactParamsText(c.in); strings.Contains(out, c.secret) {
			t.Errorf("params redactor leaked %q: %s", c.secret, out)
		}
	}
	if got := uiRedactParamsText("the token budget is large; use -u flag"); got != "the token budget is large; use -u flag" {
		t.Errorf("prose changed: %q", got)
	}
}
