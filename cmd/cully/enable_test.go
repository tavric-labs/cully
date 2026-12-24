package main

import (
	"strings"
	"testing"
)

func TestEnableCommandDispatchesComponentValidation(t *testing.T) {
	err := run([]string{"enable", "missing-component"})
	if err == nil || !strings.Contains(err.Error(), "unknown setup component") {
		t.Fatalf("enable command was not dispatched: %v", err)
	}
}
