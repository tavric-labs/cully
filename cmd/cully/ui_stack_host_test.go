package main

import (
	"strings"
	"testing"
)

func TestHostServerRejectsDockerOnlyFlags(t *testing.T) {
	for _, flag := range []string{"--prebuilt", "--ssh-agent", "--file=x.yaml", "--env-file=e", "--project=p"} {
		err := runUIStack([]string{"--host-server", flag, "status"})
		if err == nil || !strings.Contains(err.Error(), "cannot be used with --host-server") {
			t.Fatalf("%s: got %v", flag, err)
		}
	}
}

func TestHostServerRequiresLinux(t *testing.T) {
	old := nativeUIStackOS
	nativeUIStackOS = "darwin"
	defer func() { nativeUIStackOS = old }()
	err := runUIStack([]string{"--host-server", "status"})
	if err == nil || !strings.Contains(err.Error(), "Linux") {
		t.Fatalf("got %v", err)
	}
}
