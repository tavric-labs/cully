package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// repoRoot resolves the workspace root from this test file so the contract
// below reads the same manifests and skill sources that ship to clients.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate test file")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "..")
}

var manifestToolRE = regexp.MustCompile(`(?m)^\s*-\s*name:\s*(cully_[a-z_]+)\s*$`)

// Only backticked names count as tool references; bare cully_ identifiers
// such as table names are not tools.
var docToolRE = regexp.MustCompile("`(cully_[a-z_]+)`")

// manifestTools returns the cully_* tool names a deployment manifest gates.
func manifestTools(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range manifestToolRE.FindAllSubmatch(raw, -1) {
		name := string(m[1])
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		t.Fatalf("%s lists no tools", path)
	}
	return names
}

// TestToolDiscoveryMatchesManifests keeps registered tools, deployment
// manifests and the canonical skill in agreement. A tool missing from a
// manifest may be blocked or unmetered at the gateway; a name used in the
// skill but never registered sends agents down a dead end.
func TestToolDiscoveryMatchesManifests(t *testing.T) {
	var registered []string
	for _, tool := range toolRegistrations() {
		registered = append(registered, tool.name)
	}
	slices.Sort(registered)

	root := repoRoot(t)
	for _, manifest := range []string{
		filepath.Join(root, ".mcp", "servers.yaml"),
		filepath.Join(root, ".mcp", "examples", "no-oauth", "servers.yaml"),
	} {
		gated := manifestTools(t, manifest)
		slices.Sort(gated)
		if !slices.Equal(registered, gated) {
			t.Fatalf("%s gates %v, server registers %v", manifest, gated, registered)
		}
	}

	raw, err := os.ReadFile(filepath.Join(root, "skills", "cully", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range docToolRE.FindAllSubmatch(raw, -1) {
		if name := string(m[1]); !slices.Contains(registered, name) {
			t.Fatalf("skill references unregistered tool %s", name)
		}
	}
	if !strings.Contains(string(raw), "`clear_task`") {
		t.Fatal("skill does not document task unlinking")
	}
}

// TestToolInputPropertiesAreDescribed keeps every advertised input parameter documented, so a client model
// sees what each argument means and its bounds rather than only a name and a type.
func TestToolInputPropertiesAreDescribed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	server := NewServer(memory.Service{}, AuthConfig{Mode: "none", Owner: "o"}, "test")
	st, ct := sdk.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		raw, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Properties map[string]struct {
				Description string `json:"description"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		for name, p := range schema.Properties {
			if strings.TrimSpace(p.Description) == "" {
				t.Errorf("%s: input parameter %q has no description", tool.Name, name)
			}
		}
	}
}

// TestWorkspaceActionMismatchIsSpecificAndAuthenticatedFirst checks that a read action sent to the write tool
// says which tool to use, and that an unauthenticated caller gets the auth refusal before any input validation.
func TestWorkspaceActionMismatchIsSpecificAndAuthenticatedFirst(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	call := func(allow bool, tool, action string) error {
		server := sdk.NewServer(&sdk.Implementation{Name: "t", Version: "1"}, nil)
		var reg toolRegistration
		for _, r := range toolRegistrations() {
			if r.name == tool {
				reg = r
			}
		}
		reg.register(reg, server, memory.Service{}, func(context.Context, bool) (string, error) {
			if !allow {
				return "", memory.ErrForbidden
			}
			return "o", nil
		})
		st, ct := sdk.NewInMemoryTransports()
		if _, err := server.Connect(ctx, st, nil); err != nil {
			t.Fatal(err)
		}
		cs, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer cs.Close()
		res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: tool, Arguments: map[string]any{"action": action}})
		if err != nil {
			return err
		}
		if !res.IsError {
			return nil
		}
		return errors.New(res.Content[0].(*sdk.TextContent).Text)
	}
	if err := call(true, "cully_workspace_write", "board"); err == nil || !strings.Contains(err.Error(), "cully_workspace_read") || !strings.Contains(err.Error(), `"board"`) {
		t.Errorf("read action on write tool = %v", err)
	}
	if err := call(true, "cully_workspace_read", "team_create"); err == nil || !strings.Contains(err.Error(), "cully_workspace_write") {
		t.Errorf("write action on read tool = %v", err)
	}
	if err := call(true, "cully_workspace_write", "nope"); err == nil || !strings.Contains(err.Error(), "unknown workspace action") {
		t.Errorf("unknown action = %v", err)
	}
	if err := call(false, "cully_workspace_write", "board"); err == nil || strings.Contains(err.Error(), "cully_workspace_read") || !strings.Contains(err.Error(), "insufficient permission") {
		t.Errorf("unauthenticated mismatch must report the auth refusal: %v", err)
	}
}

// TestManifestDataAPIURLsPassTransportCheck keeps every manifest's data API URL usable: cleartext http to a
// non-loopback host needs the explicit opt-in, otherwise the server refuses to start.
func TestManifestDataAPIURLsPassTransportCheck(t *testing.T) {
	root := repoRoot(t)
	for _, manifest := range []string{
		filepath.Join(root, ".mcp", "servers.yaml"),
		filepath.Join(root, ".mcp", "examples", "no-oauth", "servers.yaml"),
	} {
		raw, err := os.ReadFile(manifest)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		i := strings.Index(text, "name: CULLY_DATA_API_URL")
		if i < 0 {
			t.Fatalf("%s sets no CULLY_DATA_API_URL", manifest)
		}
		m := regexp.MustCompile(`value:\s*(\S+)`).FindStringSubmatch(text[i:])
		u, err := url.Parse(m[1])
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv(memory.AllowInsecureHTTPEnv, "")
		if strings.Contains(text, "name: "+memory.AllowInsecureHTTPEnv) {
			t.Setenv(memory.AllowInsecureHTTPEnv, "true")
		}
		if err := memory.RequireSecureURL(u); err != nil {
			t.Fatalf("%s: %v", manifest, err)
		}
	}
}
