// Package content guards shipped agent instructions and docs against hidden
// text: invisible or bidirectional control characters and HTML comments can
// carry instructions a reviewer never sees but an agent reads.
package content

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"
)

// managedMarker is the one comment setup uses to recognise managed skills.
const managedMarker = "<!-- cully:skill:managed -->"

var htmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)

func hiddenRune(r rune) bool {
	switch {
	case r >= 0x200B && r <= 0x200F, // zero-width and directional marks
		r >= 0x202A && r <= 0x202E, // bidi embeddings and overrides
		r >= 0x2060 && r <= 0x2064, // word joiner and invisible operators
		r >= 0x2066 && r <= 0x2069, // bidi isolates
		r == 0xFEFF, r == 0x00AD, r == 0x180E,
		r >= 0xE0000 && r <= 0xE007F, // tag characters
		r >= 0xFE00 && r <= 0xFE0F:   // variation selectors
		return true
	}
	return unicode.Is(unicode.Cc, r) && r != '\n' && r != '\t' && r != '\r'
}

func TestShippedInstructionsHaveNoHiddenText(t *testing.T) {
	root := filepath.Join("..", "..")
	var files []string
	for _, dir := range []string{"skills", "docs", "plugins", "clients"} {
		_ = filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				if d != nil && d.IsDir() && d.Name() == "node_modules" {
					return fs.SkipDir
				}
				return nil
			}
			switch strings.ToLower(filepath.Ext(path)) {
			case ".md", ".yaml", ".yml", ".json", ".mdc", ".toml":
				files = append(files, path)
			}
			return nil
		})
	}
	for _, f := range []string{"README.md", "AGENTS.md"} {
		files = append(files, filepath.Join(root, f))
	}
	if len(files) < 5 {
		t.Fatalf("found only %d files; the scan is not reading the repo", len(files))
	}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		text := string(raw)
		for i, line := range strings.Split(text, "\n") {
			for _, r := range line {
				if hiddenRune(r) {
					t.Errorf("%s:%d has hidden character U+%04X", path, i+1, r)
					break
				}
			}
		}
		if strings.Contains(filepath.ToSlash(path), "/skills/") {
			for _, c := range htmlComment.FindAllString(text, -1) {
				if c != managedMarker {
					t.Errorf("%s contains HTML comment %q; skills must show every instruction", path, c)
				}
			}
		}
	}
}
