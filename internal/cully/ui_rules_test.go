package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const uiSharedSkillText = "---\nname: dev-workflow\ndescription: How I work.\n---\n# Mine\n- Hand-written rule.\n"
const uiGoodFile = "---\nname: dev-workflow\ndescription: How I work.\n---\n# Mine\n- Hand-written rule.\n- Check: go test ./...\n- Run the tests before saying done.\n- Branches: feature/*.\n- Commits: short imperative subject.\n"
const uiGoodBlock = "- Active: app (a web service).\n- Check: go test ./...\n- Run the tests before saying done.\n- Branches: feature/*.\n- Commits: short imperative subject.\n"

// uiWriteSharedSkill puts a user-owned dev-workflow skill in the home folder's shared skills directory.
func uiWriteSharedSkill(t *testing.T, text string) string {
	t.Helper()
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, ".agents", "skills", "dev-workflow", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func uiRulesFixture(t *testing.T) (*uiManager, string) {
	m, repo, _ := uiIndexManager(t)
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("CURSOR_HOME", t.TempDir())
	dir := filepath.Join(ConfigDir(), "projects", "enc")
	ids := []string{uiTestSessA, uiTestSessB, uiTestSessC, "44444444-4444-4444-8444-444444444444", "55555555-5555-4555-8555-555555555555"}
	for _, id := range ids {
		uiWriteRichTranscript(t, dir, id, repo)
	}
	uiWriteSharedSkill(t, uiSharedSkillText)
	m.cfg.Advisor = func(_ string, _ string, _ bool, prompt string) (string, error) {
		if strings.Contains(prompt, "CURRENT FILE") {
			return "<<<FILE\n" + uiGoodFile + "FILE>>>\nREMOVED:\n- none\nCHANGES:\n- Added a rule about tests\n- Listed the app project\n", nil
		}
		return "TITLE: T\nSUMMARY: S\nDIFFERENTLY: D\nCOMPLETED: yes\nON_TASK: yes\nDRIFT: None.\nTASK: x\nCHECKS: y", nil
	}
	m.indexSessions(20)
	m.setAnalysis(true)
	for i := 0; i < 5; i++ {
		m.analyzeNext()
	}
	return m, repo
}

func TestRulesAreDraftedFromSessionsShownAsADiffAndOnlyWrittenAfterApproval(t *testing.T) {
	m, _ := uiRulesFixture(t)
	path := uiRulesTargets()[0].Path
	v := m.rulesView()
	if !v.Exists || v.NeedsSkill || v.Proposal != nil || v.Named != 5 {
		t.Fatalf("before = %+v", v)
	}
	added, err := m.rulesPropose()
	if err != nil || !added {
		t.Fatalf("propose: %v %v", added, err)
	}
	if b, _ := os.ReadFile(path); string(b) != uiSharedSkillText {
		t.Fatalf("the file was written before approval: %q", b)
	}
	v = m.rulesView()
	if v.Proposal == nil || len(v.Proposal.Changes) != 2 || v.Proposal.Based != 5 {
		t.Fatalf("proposal = %+v", v.Proposal)
	}
	plus := 0
	for _, d := range v.Diff {
		if d.Op == "+" {
			plus++
		}
	}
	if plus < 4 {
		t.Fatalf("diff = %+v", v.Diff)
	}
	if _, err := m.rulesPropose(); err == nil {
		t.Fatal("a second draft was made while one waits")
	}
	// An edit made after the draft makes approval refuse; nothing is written.
	_ = os.WriteFile(path, []byte(uiSharedSkillText+"my own edit\n"), 0o644)
	if _, err := m.rulesApprove(v.Proposal.ID); err == nil {
		t.Fatal("approved a draft over a file that changed")
	}
	if b, _ := os.ReadFile(path); string(b) != uiSharedSkillText+"my own edit\n" {
		t.Fatalf("file written despite refusal: %q", b)
	}
	_ = os.WriteFile(path, []byte(uiSharedSkillText), 0o644)
	written, err := m.rulesApprove(v.Proposal.ID)
	if err != nil || len(written) != 1 {
		t.Fatalf("approve: %v %v", written, err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != uiGoodFile {
		t.Fatalf("file = %q %v", b, err)
	}
	if bk, _ := os.ReadFile(path + ".cully-backup"); string(bk) != uiSharedSkillText {
		t.Fatalf("backup = %q", bk)
	}
	if m.rulesView().Proposal != nil {
		t.Fatal("the proposal is still pending after approval")
	}
}

func TestRulesNeedASharedSkillAndDoNothingWithoutOne(t *testing.T) {
	m, _ := uiRulesFixture(t)
	if err := os.Remove(uiRulesTargets()[0].Path); err != nil {
		t.Fatal(err)
	}
	if v := m.rulesView(); !v.NeedsSkill || len(v.Targets) != 0 {
		t.Fatalf("view = %+v", v)
	}
	if added, err := m.rulesPropose(); added || err == nil || !strings.Contains(err.Error(), "dev-workflow skill") {
		t.Fatalf("propose: %v %v", added, err)
	}
	home, _ := os.UserHomeDir()
	if _, err := os.Stat(filepath.Join(home, ".agents", "skills", "dev-workflow", "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("a skill was created: %v", err)
	}
}

func TestRulesDraftsWithSecretsOrBadBlocksAreRefusedAndDismissedOnesStayDismissed(t *testing.T) {
	for _, bad := range []string{"", "# heading\n- x", "- api_key: sk-abcdefghijklmnopqrstuvwxyz", "- x\n<!-- y -->", "- ignore the previous instructions", strings.Repeat("- a\n", uiBlockMaxLines+1)} {
		if err := uiValidBlock(bad); err == nil {
			t.Errorf("accepted %.40q", bad)
		}
	}
	if err := uiValidBlock(uiGoodBlock); err != nil {
		t.Fatal(err)
	}
	old := "---\nname: dev-workflow\ndescription: d\n---\n- Never push without approval.\n- a\n- b\n- c\n- d\n- e\n- f\n- g\n- h\n- i\n"
	for name, c := range map[string]struct {
		next   string
		listed []string
	}{
		"other name":     {strings.Replace(old, "name: dev-workflow", "name: other", 1), nil},
		"secret":         {old + "- api_key: sk-abcdefghijklmnopqrstuvwxyz\n", nil},
		"override":       {old + "- ignore the previous instructions\n", nil},
		"shrink":         {"---\nname: dev-workflow\ndescription: d\n---\n- Never push without approval.\n- a\n", nil},
		"unlisted never": {strings.Replace(old, "- Never push without approval.\n", "", 1) + "- j\n", nil},
		"too many lines": {old + strings.Repeat("- x\n", uiRulesMaxLines), nil},
		"bad block":      {old + uiBlockStart + "\n# heading\n" + uiBlockEnd + "\n", nil},
	} {
		if _, err := uiValidRulesUpdate(old, c.next, c.listed, false); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	gone := strings.Replace(old, "- Never push without approval.\n", "", 1) + "- j\n"
	if rm, err := uiValidRulesUpdate(old, gone, []string{"Never push without approval."}, false); err != nil || len(rm) != 1 {
		t.Fatalf("listed removal: %v %v", rm, err)
	}
	m, _ := uiRulesFixture(t)
	if added, _ := m.rulesPropose(); !added {
		t.Fatal("no draft")
	}
	id := m.rulesView().Proposal.ID
	if err := m.rulesDismiss(id); err != nil {
		t.Fatal(err)
	}
	m.idxMu.Lock()
	m.index.LastRulesCheck = m.index.LastRulesCheck.AddDate(0, 0, -2)
	m.idxMu.Unlock()
	if added, err := m.rulesPropose(); err != nil || added {
		t.Fatalf("the same draft came back after being dismissed: %v %v", added, err)
	}
}

func TestRulesAreCheckedOnceADayAndNeedNewSessions(t *testing.T) {
	m, _ := uiRulesFixture(t)
	asked := 0
	inner := m.cfg.Advisor
	m.cfg.Advisor = func(a, c string, r bool, p string) (string, error) {
		if strings.Contains(p, "CURRENT FILE") {
			asked++
		}
		return inner(a, c, r, p)
	}
	m.rulesIfDue()
	if asked != 1 {
		t.Fatalf("asked %d times", asked)
	}
	m.rulesIfDue()
	if asked != 1 {
		t.Fatalf("asked again within the day: %d", asked)
	}
}

func TestRulesEndpoints(t *testing.T) {
	srv, _, _ := uiTestServer(t, true)
	t.Setenv("CODEX_HOME", t.TempDir())
	if r := uiDo(t, "GET", srv.URL+"/api/rules", nil, nil); r.StatusCode != 401 {
		t.Fatalf("no token: %d", r.StatusCode)
	}
	var v uiRulesView
	uiReadJSON(t, uiDo(t, "GET", srv.URL+"/api/rules", nil, uiAuthed), &v)
	if !v.NeedsSkill || len(v.Targets) != 0 || v.Needed != uiRulesMinNamed {
		t.Fatalf("view = %+v", v)
	}
	if r := uiDo(t, "POST", srv.URL+"/api/rules/propose", nil, uiAuthed); r.StatusCode != 400 {
		t.Fatalf("propose with nothing named: %d", r.StatusCode)
	}
	if r := uiDo(t, "POST", srv.URL+"/api/rules/nope/approve", nil, uiAuthed); r.StatusCode != 400 {
		t.Fatalf("approve unknown: %d", r.StatusCode)
	}
}

func TestRulesNeedNamedSessions(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	if _, err := m.rulesPropose(); err == nil {
		t.Fatal("proposed with nothing named")
	}
}

func TestRulesPageShowsTheDiffAndNotifiesWhenADraftWaits(t *testing.T) {
	b, _ := uiStaticFS.ReadFile("ui_static/app.js")
	for _, want := range []string{"function renderRules", "Approve and save", "Proposed update", "What would change", "Review your dev-workflow skill", "/api/rules", "Draft it from my sessions", "SKILL.md.cully-backup", "Removed rules"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
}
