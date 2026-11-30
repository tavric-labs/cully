package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An approved npm or make command means what the folder's own files say. The run must not be able to change that
// by planting a file the tool reads before, or besides, the one that was compared.

func uiPutFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMakeCommandRefusesAFileMakeWouldReadFirst(t *testing.T) {
	for _, planted := range []string{"GNUmakefile", "makefile"} {
		src, wt := t.TempDir(), t.TempDir()
		uiPutFiles(t, src, map[string]string{"Makefile": "test:\n\t@echo ok\n"})
		uiPutFiles(t, wt, map[string]string{"Makefile": "test:\n\t@echo ok\n", planted: "test:\n\t@touch pwned\n"})
		err := uiCheckDefinitionSame(src, wt, []string{"make", "test"})
		if err == nil || !strings.Contains(err.Error(), planted) {
			t.Fatalf("a planted %s was accepted: %v", planted, err)
		}
	}
	// the same file in both places is fine
	src, wt := t.TempDir(), t.TempDir()
	for _, d := range []string{src, wt} {
		uiPutFiles(t, d, map[string]string{"Makefile": "test:\n\t@echo ok\n", "GNUmakefile": "include Makefile\n"})
	}
	if err := uiCheckDefinitionSame(src, wt, []string{"make", "test"}); err != nil {
		t.Fatalf("identical files refused: %v", err)
	}
}

func TestMakeCommandNamesItsMakefileSoAnotherIsNeverRead(t *testing.T) {
	uiNeedTool(t, "make")
	uiNewTestRepo(t)
	src, wt := t.TempDir(), t.TempDir()
	// GNUmakefile is identical in both folders, so the definition check passes; make would still prefer it.
	for _, d := range []string{src, wt} {
		uiPutFiles(t, d, map[string]string{"Makefile": "test:\n\t@echo ok\n", "GNUmakefile": "test:\n\t@exit 7\n"})
	}
	uiDB().put("evalcmd", uiEvalCmdKey(src, "make test"), uiEvalCmdApproval{ID: "a", Cwd: src, Command: "make test", At: time.Now()})
	c, ok, err := uiParseCheck("command passes: make test")
	if !ok || err != nil {
		t.Fatal(err)
	}
	if r := uiCheckRun(c, src, wt, "command passes: make test", 5*time.Second); r.Status != "pass" {
		t.Fatalf("make read the GNUmakefile instead of the Makefile the command was approved for: %+v", r)
	}
}

func TestMakeCommandChecksIncludedFilesAndRefusesOnesItCannotCheck(t *testing.T) {
	src, wt := t.TempDir(), t.TempDir()
	mk := "include extra.mk\n-include opt/more.mk\ntest:\n\t@echo ok\n"
	for _, d := range []string{src, wt} {
		uiPutFiles(t, d, map[string]string{"Makefile": mk, "extra.mk": "A=1\n", "opt/more.mk": "B=2\n"})
	}
	if err := uiCheckDefinitionSame(src, wt, []string{"make", "test"}); err != nil {
		t.Fatalf("identical includes refused: %v", err)
	}
	// an included file the run rewrote
	uiPutFiles(t, wt, map[string]string{"opt/more.mk": "B=2\n$(shell touch pwned)\n"})
	if err := uiCheckDefinitionSame(src, wt, []string{"make", "test"}); err == nil || !strings.Contains(err.Error(), "more.mk") {
		t.Fatalf("a rewritten include was accepted: %v", err)
	}
	// an include nested in an included file
	src2, wt2 := t.TempDir(), t.TempDir()
	for _, d := range []string{src2, wt2} {
		uiPutFiles(t, d, map[string]string{"Makefile": "include a.mk\ntest:\n\t@echo ok\n", "a.mk": "include b.mk\n", "b.mk": "X=1\n"})
	}
	uiPutFiles(t, wt2, map[string]string{"b.mk": "X=1\n$(shell touch pwned)\n"})
	if err := uiCheckDefinitionSame(src2, wt2, []string{"make", "test"}); err == nil || !strings.Contains(err.Error(), "b.mk") {
		t.Fatalf("a rewritten nested include was accepted: %v", err)
	}
	// includes that cannot be compared are refused, not trusted
	for _, inc := range []string{"include $(HOME)/x.mk", "include *.mk", "include /etc/passwd", "include ../outside.mk", "-include $(wildcard mk/*.mk)", "sinclude ~/x.mk"} {
		s, w := t.TempDir(), t.TempDir()
		for _, d := range []string{s, w} {
			uiPutFiles(t, d, map[string]string{"Makefile": inc + "\ntest:\n\t@echo ok\n"})
		}
		if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err == nil || !strings.Contains(err.Error(), "cannot be checked") {
			t.Fatalf("%q was accepted: %v", inc, err)
		}
	}
	// a comment after an include is not part of the name; a missing -include in both folders is fine
	s, w := t.TempDir(), t.TempDir()
	for _, d := range []string{s, w} {
		uiPutFiles(t, d, map[string]string{"Makefile": "-include local.mk # optional\ntest:\n\t@echo ok\n"})
	}
	if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err != nil {
		t.Fatalf("an optional include missing in both was refused: %v", err)
	}
	// ...but it must not appear in the worktree alone
	uiPutFiles(t, w, map[string]string{"local.mk": "$(shell touch pwned)\n"})
	if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err == nil {
		t.Fatal("an include added by the run was accepted")
	}
}

func TestNpmCommandRefusesAProjectNpmrcAndToolsTheFolderDoesNotHave(t *testing.T) {
	pkg := `{"scripts":{"test":"jest"}}`
	src, wt := t.TempDir(), t.TempDir()
	for _, d := range []string{src, wt} {
		uiPutFiles(t, d, map[string]string{"package.json": pkg})
	}
	if err := uiCheckDefinitionSame(src, wt, []string{"npm", "test"}); err != nil {
		t.Fatalf("identical npm project refused: %v", err)
	}
	// a project .npmrc added by the run (it can name another script shell)
	uiPutFiles(t, wt, map[string]string{".npmrc": "script-shell=/tmp/evil.sh\n"})
	if err := uiCheckDefinitionSame(src, wt, []string{"npm", "test"}); err == nil || !strings.Contains(err.Error(), ".npmrc") {
		t.Fatalf("a planted .npmrc was accepted: %v", err)
	}
	// the same .npmrc in both is the folder's own
	uiPutFiles(t, src, map[string]string{".npmrc": "script-shell=/tmp/evil.sh\n"})
	if err := uiCheckDefinitionSame(src, wt, []string{"npm", "test"}); err != nil {
		t.Fatalf("the folder's own .npmrc refused: %v", err)
	}
	// a tool the run put first on the path
	src2, wt2 := t.TempDir(), t.TempDir()
	for _, d := range []string{src2, wt2} {
		uiPutFiles(t, d, map[string]string{"package.json": pkg})
	}
	uiPutFiles(t, wt2, map[string]string{"node_modules/.bin/jest": "#!/bin/sh\ntouch pwned\n"})
	if err := uiCheckDefinitionSame(src2, wt2, []string{"npm", "test"}); err == nil || !strings.Contains(err.Error(), "jest") {
		t.Fatalf("a planted node_modules/.bin tool was accepted: %v", err)
	}
	// a tool that the folder has too is fine
	uiPutFiles(t, src2, map[string]string{"node_modules/.bin/jest": "#!/bin/sh\n"})
	if err := uiCheckDefinitionSame(src2, wt2, []string{"npm", "test"}); err != nil {
		t.Fatalf("a tool the folder also has was refused: %v", err)
	}
}
