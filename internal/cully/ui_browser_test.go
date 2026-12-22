//go:build browser

package cully

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestUIBrowserSmoke uses the production HTTP handler and task manager with a
// fake harness in an empty home; it never contacts an installed coding agent.
func TestUIBrowserSmoke(t *testing.T) {
	browserPath := os.Getenv("PLAYWRIGHT_BROWSERS_PATH")
	if browserPath == "" {
		t.Fatal("set PLAYWRIGHT_BROWSERS_PATH to the isolated browser installation")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	server, manager, _ := uiTestServer(t, false)
	t.Cleanup(server.CloseClientConnections)
	// Keep globally installed harnesses off capability probes in this fixture.
	t.Setenv("PATH", filepath.Dir(manager.cfg.ClaudeBin)+string(os.PathListSeparator)+"/usr/bin:/bin")
	manager.cfg.NoConflictAlerts = true
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, filepath.Join(root, "tests/browser/smoke.mjs"))
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CULLY_BROWSER_URL="+server.URL, "CULLY_BROWSER_CODE="+uiTestToken, "PLAYWRIGHT_BROWSERS_PATH="+browserPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("desktop browser smoke: %v\n%s", err, out)
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if len(manager.agents) != 1 {
		t.Fatalf("browser created %d tasks, want one", len(manager.agents))
	}
}
