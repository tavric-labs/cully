package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// One oversized transcript line (a pasted image or a huge tool result) must not blank the signals for the
// whole transcript: the entries around it are still read.
func TestTailEntriesSkipsAnOversizedLineInsteadOfDroppingEverything(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	small := `{"message":{"role":"user","content":"hello"}}` + "\n"
	huge := `{"message":{"role":"user","content":"` + strings.Repeat("x", 5<<20) + `"}}` + "\n"
	if err := os.WriteFile(path, []byte(small+huge+small), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := tailEntries(path, 100); len(got) != 2 {
		t.Fatalf("read %d entries, want the 2 normal ones around the oversized line", len(got))
	}
}
