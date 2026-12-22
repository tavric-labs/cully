package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestFlagsAndHelp(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"--unknown"}, {"unexpected"}} {
		var output bytes.Buffer
		if code, err := run(args, &output); code != 2 || err == nil {
			t.Fatalf("%v: code=%d error=%v", args, code, err)
		}
	}
	var output bytes.Buffer
	if code, err := run([]string{"--help"}, &output); code != 0 || err != nil || !strings.Contains(output.String(), "oauth") {
		t.Fatalf("help: %d %v %q", code, err, output.String())
	}
}
func TestServeRejectsUnsupportedAuth(t *testing.T) {
	t.Setenv("CULLY_AUTH_MODE", "unsupported")
	t.Setenv("CULLY_MCP_AUTH_MODE", "unsupported")
	var output bytes.Buffer
	if code, err := run(nil, &output); code != 1 || err == nil {
		t.Fatalf("unconfigured MCP started: %d %v", code, err)
	}
}
