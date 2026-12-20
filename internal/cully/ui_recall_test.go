package cully

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalRecallFindsNamedSessionsByKeyword(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	dir := filepath.Join(ConfigDir(), "projects", "enc")
	for _, id := range []string{uiTestSessA, uiTestSessB, uiTestSessC} {
		uiWriteRichTranscript(t, dir, id, repo)
	}
	m.cfg.Advisor = func(_ string, _ string, _ bool, _ string) (string, error) {
		return "TITLE: Fix the login bug\nSUMMARY: S\nDIFFERENTLY: Write a regression test first\nCOMPLETED: yes\nON_TASK: yes\nDRIFT: None.\nTASK: Fix login\nCHECKS: login works", nil
	}
	m.indexSessions(10)
	m.setAnalysis(true)
	for i := 0; i < 3; i++ {
		m.analyzeNext()
	}
	got := m.localRecall("please fix the login problem again")
	if got == "" || !strings.Contains(got, "login") || !strings.Contains(got, "regression test") {
		t.Fatalf("recall = %q", got)
	}
	if strings.Count(got, "\n") >= uiRecallHits {
		t.Fatalf("too many hits: %q", got)
	}
	if m.localRecall("kubernetes ingress certificates") != "" {
		t.Fatal("matched an unrelated task")
	}
	t.Setenv("CULLY_MEMORY", "local")
	if !m.useLocalRecall() {
		t.Fatal("pinned local mode did not use local recall")
	}
	t.Setenv("CULLY_MEMORY", "mcp")
	if m.useLocalRecall() {
		t.Fatal("pinned mcp mode used local recall")
	}
}

func TestRecallReplaceIsIncremental(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := uiDB()
	if !st.hasRecall() {
		t.Skip("no FTS5")
	}
	if err := st.recallReplace([][2]string{{"a", "alpha login"}, {"b", "beta cache"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.recallReplace([][2]string{{"b", "beta cache"}, {"c", "gamma login"}}); err != nil {
		t.Fatal(err)
	}
	got := st.recallSearch(`"login"`, 5)
	if len(got) != 1 || got[0] != "c" {
		t.Fatalf("login = %v", got)
	}
	if got := st.recallSearch(`"cache"`, 5); len(got) != 1 || got[0] != "b" {
		t.Fatalf("cache = %v", got)
	}
	if err := st.recallReplace([][2]string{{"b", "beta zebra"}}); err != nil {
		t.Fatal(err)
	}
	if len(st.recallSearch(`"cache"`, 5)) != 0 || len(st.recallSearch(`"zebra"`, 5)) != 1 {
		t.Fatal("changed row not rewritten")
	}
}
