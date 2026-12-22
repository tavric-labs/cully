package cully

import (
	"bytes"
	"strings"
	"testing"
)

func TestNativeMemoryIsOptIn(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Setenv("CULLY_RUN_ACTIVE", "")
	t.Setenv("MODEL_HINT_GUARD", "")
	start := continuityCommand("/bin/cully", "claude", "start")
	prompt := continuityCommand("/bin/cully", "claude", "prompt")
	run := func(event string) string {
		var out bytes.Buffer
		RunContinuityHook("claude", event, strings.NewReader(`{"session_id":"s1"}`), &out)
		return out.String()
	}

	if got := run("start"); got != "" {
		t.Fatalf("native start without opt-in wrote %q", got)
	}
	if scopedHookCommand(start) == start {
		t.Fatal("start hook is unguarded without opt-in")
	}
	if err := SetNativeMemory(true); err != nil {
		t.Fatal(err)
	}
	if got := run("start"); !strings.Contains(got, "cully_context") || !strings.Contains(got, "cully_log") {
		t.Fatalf("native start with opt-in wrote %q", got)
	}
	if got := run("prompt") + run("stop"); got != "" {
		t.Fatalf("other native events wrote %q", got)
	}
	if scopedHookCommand(start) != start || scopedHookCommand(prompt) == prompt {
		t.Fatal("only the start hook should be unguarded")
	}
	if unscopedHookCommand(scopedHookCommand(prompt)) != prompt {
		t.Fatal("guarded hooks are no longer recognised")
	}
	if err := SetNativeMemory(false); err != nil {
		t.Fatal(err)
	}
	if got := run("start"); got != "" || scopedHookCommand(start) == start {
		t.Fatal("opt-out did not take effect")
	}
}

func TestNativeMemoryUninstall(t *testing.T) {
	isolateAgentHome(t)
	if err := SetNativeMemory(true); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall("codex"); err != nil {
		t.Fatal(err)
	}
	if !nativeMemoryEnabled() {
		t.Fatal("uninstalling one agent cleared the other agents' memory choice")
	}
	if err := Uninstall("all"); err != nil {
		t.Fatal(err)
	}
	if nativeMemoryEnabled() {
		t.Fatal("full uninstall kept native memory enabled")
	}
}
