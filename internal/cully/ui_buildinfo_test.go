package cully

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestInfoCarriesBuild(t *testing.T) {
	srv, _, _ := uiTestServer(t, false)
	res := uiDo(t, "GET", srv.URL+"/api/info", nil, uiAuthed)
	b, _ := io.ReadAll(res.Body)
	var info struct {
		Build map[string]any `json:"build"`
	}
	if err := json.Unmarshal(b, &info); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"version", "go", "os", "arch"} {
		if s, _ := info.Build[k].(string); s == "" {
			t.Fatalf("build.%s missing in %s", k, b)
		}
	}
	if strings.Contains(string(b), "token") && strings.Contains(string(info.Build["version"].(string)), "/") {
		t.Fatal("version looks like a path")
	}
}
