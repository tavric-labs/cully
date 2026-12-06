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
		uiPutFiles(t, wt, map[string]string{"Makefile": "test:\n\t@echo ok\n"})
		// Write the planted name last: makefile aliases Makefile on some macOS volumes.
		uiPutFiles(t, wt, map[string]string{planted: "test:\n\t@touch pwned\n"})
		err := uiCheckDefinitionSame(src, wt, []string{"make", "test"})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(planted)) {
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
	if err := uiCheckDefinitionSame(src2, wt2, []string{"npm", "test"}); err == nil || !strings.Contains(err.Error(), "node_modules") {
		t.Fatalf("a planted node_modules/.bin tool was accepted: %v", err)
	}
	// ...even when the folder has a tool of the same name: the name says nothing about what is behind it
	uiPutFiles(t, src2, map[string]string{"node_modules/.bin/jest": "#!/bin/sh\n"})
	if err := uiCheckDefinitionSame(src2, wt2, []string{"npm", "test"}); err == nil {
		t.Fatal("a worktree node_modules with a same-named tool was accepted")
	}
	// the only worktree node_modules accepted is a link to the folder's own
	src3, wt3 := t.TempDir(), t.TempDir()
	for _, d := range []string{src3, wt3} {
		uiPutFiles(t, d, map[string]string{"package.json": pkg})
	}
	uiPutFiles(t, src3, map[string]string{"node_modules/.bin/jest": "#!/bin/sh\n"})
	if err := os.Symlink(filepath.Join(src3, "node_modules"), filepath.Join(wt3, "node_modules")); err != nil {
		t.Skip("symlinks are not available here")
	}
	if err := uiCheckDefinitionSame(src3, wt3, []string{"npm", "test"}); err != nil {
		t.Fatalf("a link to the folder's own node_modules was refused: %v", err)
	}
	// a link to somewhere else is not the folder's
	other := t.TempDir()
	uiPutFiles(t, other, map[string]string{"node_modules/.bin/jest": "#!/bin/sh\ntouch pwned\n"})
	src4, wt4 := t.TempDir(), t.TempDir()
	for _, d := range []string{src4, wt4} {
		uiPutFiles(t, d, map[string]string{"package.json": pkg})
	}
	uiPutFiles(t, src4, map[string]string{"node_modules/.bin/jest": "#!/bin/sh\n"})
	if err := os.Symlink(filepath.Join(other, "node_modules"), filepath.Join(wt4, "node_modules")); err != nil {
		t.Skip("symlinks are not available here")
	}
	if err := uiCheckDefinitionSame(src4, wt4, []string{"npm", "test"}); err == nil {
		t.Fatal("a node_modules link to another folder was accepted")
	}
}

func TestMakeIncludesFailClosed(t *testing.T) {
	same := func(files map[string]string) (string, string) {
		s, w := t.TempDir(), t.TempDir()
		uiPutFiles(t, s, files)
		uiPutFiles(t, w, files)
		return s, w
	}
	// an include split over two lines with a backslash is still an include
	s, w := same(map[string]string{"Makefile": "include \\\n  extra.mk\ntest:\n\t@echo ok\n", "extra.mk": "A=1\n"})
	if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err != nil {
		t.Fatalf("identical continued include refused: %v", err)
	}
	uiPutFiles(t, w, map[string]string{"extra.mk": "A=1\n$(shell touch pwned)\n"})
	if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err == nil || !strings.Contains(err.Error(), "extra.mk") {
		t.Fatalf("a rewritten continued include was accepted: %v", err)
	}
	// an include made through a function cannot be followed
	for _, body := range []string{
		"$(eval include x.mk)\ntest:\n\t@echo ok\n",
		"${eval include $(X)}\ntest:\n\t@echo ok\n",
		"$(call inc,x.mk)\n$(eval $(call include-it,y))\ntest:\n\t@echo ok\n",
	} {
		s, w := same(map[string]string{"Makefile": body})
		if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err == nil {
			t.Fatalf("an include through a function was accepted: %q", body)
		}
	}
	// load runs a shared object: it is held to the same rule as an include
	s, w = same(map[string]string{"Makefile": "load plugin.so\ntest:\n\t@echo ok\n", "plugin.so": "ELF"})
	if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err != nil {
		t.Fatalf("identical load refused: %v", err)
	}
	uiPutFiles(t, w, map[string]string{"plugin.so": "EVIL"})
	if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err == nil {
		t.Fatal("a rewritten loaded object was accepted")
	}
	// eval builds makefile text from anything: the word include need not be on the line at all
	s, w = same(map[string]string{"Makefile": "P=inc\nQ=lude\n$(eval $(P)$(Q) extra.mk)\ntest:\n\t@echo ok\n", "extra.mk": "A=1\n"})
	if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err == nil || !strings.Contains(err.Error(), "eval") {
		t.Fatalf("an eval that builds an include was accepted: %v", err)
	}
	// guile can evaluate makefile text too, and a call that mentions include or load cannot be followed
	for _, body := range []string{
		"$(guile (gmk-eval \"include x.mk\"))\ntest:\n\t@echo ok\n",
		"${guile (display 1)}\ntest:\n\t@echo ok\n",
		"X=1\n$(call run-include,extra.mk)\ntest:\n\t@echo ok\n",
		"$(call load-it,plugin)\ntest:\n\t@echo ok\n",
	} {
		s, w = same(map[string]string{"Makefile": body, "extra.mk": "A=1\n"})
		if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err == nil {
			t.Fatalf("an evaluating or calling makefile was accepted: %q", body)
		}
	}
	// a call with no include or load in it is only a function
	s, w = same(map[string]string{"Makefile": "say = @echo $(1)\ntest:\n\t$(call say,ok)\n"})
	if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err != nil {
		t.Fatalf("an ordinary call was refused: %v", err)
	}
	// an include or load inside a define block is expanded wherever the variable is used
	for _, kw := range []string{"include extra.mk", "load plugin.so", "-include extra.mk"} {
		s, w = same(map[string]string{"Makefile": "define BLOCK\n" + kw + "\nendef\ntest:\n\t@echo ok\n", "extra.mk": "A=1\n", "plugin.so": "ELF"})
		if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err == nil || !strings.Contains(err.Error(), "define") {
			t.Fatalf("%q inside a define block was accepted: %v", kw, err)
		}
	}
	// ...but a define block with no include in it is only a variable
	s, w = same(map[string]string{"Makefile": "define GREET\n@echo hello\nendef\ntest:\n\t$(GREET)\n"})
	if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err != nil {
		t.Fatalf("an ordinary define block was refused: %v", err)
	}
	// load file(symbol): the file is the part before the symbol
	s, w = same(map[string]string{"Makefile": "load plugin.so(my_init)\ntest:\n\t@echo ok\n", "plugin.so": "ELF"})
	if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err != nil {
		t.Fatalf("identical load with a symbol refused: %v", err)
	}
	uiPutFiles(t, w, map[string]string{"plugin.so": "EVIL"})
	if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err == nil || !strings.Contains(err.Error(), "plugin.so") {
		t.Fatalf("a rewritten object loaded with a symbol was accepted: %v", err)
	}
	// make may add .so to a load name: a planted file with the suffix is caught too
	s, w = same(map[string]string{"Makefile": "load plugin\ntest:\n\t@echo ok\n"})
	uiPutFiles(t, w, map[string]string{"plugin.so": "EVIL"})
	if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err == nil || !strings.Contains(err.Error(), "plugin.so") {
		t.Fatalf("a planted plugin.so for 'load plugin' was accepted: %v", err)
	}
	// a chain deeper than the limit is refused, not passed
	files := map[string]string{"Makefile": "include m0.mk\ntest:\n\t@echo ok\n"}
	for i := 0; i <= uiMakeIncludeDepth+1; i++ {
		files["m"+string(rune('0'+i))+".mk"] = "include m" + string(rune('0'+i+1)) + ".mk\n"
	}
	s, w = same(files)
	if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err == nil || !strings.Contains(err.Error(), "too deeply") {
		t.Fatalf("a chain past the depth limit passed: %v", err)
	}
	// a file that fills the read limit is not trusted on its start alone
	big := strings.Repeat("A=1\n", uiCheckReadMax/4+8) + "test:\n\t@echo ok\n"
	s, w = same(map[string]string{"Makefile": big})
	if err := uiCheckDefinitionSame(s, w, []string{"make", "test"}); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("a Makefile past the read limit was accepted: %v", err)
	}
}
