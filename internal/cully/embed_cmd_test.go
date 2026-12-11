package cully

import (
	"bytes"
	"strings"
	"testing"
)

func TestEmbedCommandStatusAndCalibrateNeedSetup(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Setenv("CULLY_EMBED_MODEL", "")
	var b bytes.Buffer
	if err := RunEmbed(&b, []string{"status"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"BAAI/bge-small-en-v1.5", "set up: false", "merge 0.900, related 0.780", "not measured", "word overlap"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("status lacks %q:\n%s", want, b.String())
		}
	}
	if err := RunEmbed(&b, []string{"calibrate"}); err == nil || !strings.Contains(err.Error(), "cully embed setup") {
		t.Fatalf("calibrate without a model must say what to do: %v", err)
	}
	if err := RunEmbed(&b, nil); err == nil {
		t.Fatal("usage expected")
	}
	b.Reset()
	t.Setenv("CULLY_EMBED_MODEL", "nonsense")
	_ = RunEmbed(&b, []string{"status"})
	if !strings.Contains(b.String(), "unknown model") {
		t.Fatalf("an unknown model must be said:\n%s", b.String())
	}
}
