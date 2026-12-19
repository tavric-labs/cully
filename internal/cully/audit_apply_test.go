package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSuggestionMarkerDistinguishesLongSuggestionsWithSharedPrefix(t *testing.T) {
	prefix := strings.Repeat("Use the graphify query before reading files in ", 2)
	a, b := prefix+"module alpha", prefix+"module beta"
	if suggestionMarker(a) == suggestionMarker(b) {
		t.Fatalf("different suggestions share marker %q", suggestionMarker(a))
	}
	path := filepath.Join(t.TempDir(), "SKILL.md")
	if err := appendInstructionFile(path, "rule A", suggestionMarker(a)); err != nil {
		t.Fatal(err)
	}
	if err := appendInstructionFile(path, "rule B", suggestionMarker(b)); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "rule B") {
		t.Fatalf("second rule dropped:\n%s", data)
	}
	// idempotent for the same suggestion
	if err := appendInstructionFile(path, "rule B", suggestionMarker(b)); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if strings.Count(string(data), "rule B") != 1 {
		t.Fatalf("rule B duplicated:\n%s", data)
	}
}

func TestSuggestionMarkerStaysValidUTF8AndCommentSafe(t *testing.T) {
	m := suggestionMarker("x" + strings.Repeat("é", 40) + " --> x")
	if !utf8.ValidString(m) || strings.Contains(m, "-->") {
		t.Fatalf("unsafe marker %q", m)
	}
}

func TestClipTextKeepsValidUTF8(t *testing.T) {
	got := clipText(strings.Repeat("é", 10), 5)
	if !utf8.ValidString(got) {
		t.Fatalf("clipText split a rune: %q", got)
	}
}
