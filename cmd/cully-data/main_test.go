package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestVersionAndUsage(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	if err := run([]string{"version"}, &output); err != nil || output.String() != "cully-data "+version+"\n" {
		t.Fatalf("version=%q, %v", output.String(), err)
	}
	for _, args := range [][]string{{"unknown"}, {"version", "unexpected"}} {
		if err := run(args, &output); err == nil || !strings.Contains(err.Error(), "usage:") {
			t.Fatalf("%v: %v", args, err)
		}
	}
}
func TestServeRequiresDatabaseConfiguration(t *testing.T) {
	t.Setenv("CULLY_DATABASE_URL", "")
	var output bytes.Buffer
	if err := run([]string{"serve"}, &output); err == nil {
		t.Fatal("unconfigured database server started")
	}
}
