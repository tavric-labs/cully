package content

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var cullyVar = regexp.MustCompile(`CULLY_[A-Z0-9_]*[A-Z0-9_]`)

// docsOnlyVars lists CULLY_* names that docs mention but no non-doc file
// contains. Each entry needs a written reason; keep this list short.
var docsOnlyVars = map[string]string{
	// Example: "CULLY_EXAMPLE": "reason it is documented but not read by this repository",
}

// walkText calls fn for every regular file under root, skipping VCS and
// dependency directories and files over 4 MiB.
func walkText(t *testing.T, root string, skip func(rel string, dir bool) bool, fn func(rel string, data []byte)) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "dist", "build", ".claude":
				return fs.SkipDir
			}
			if skip(rel, true) {
				return fs.SkipDir
			}
			return nil
		}
		if skip(rel, false) || !d.Type().IsRegular() {
			return nil
		}
		if info, err := d.Info(); err != nil || info.Size() > 4<<20 {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		fn(rel, data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// anyPrefix reports whether a name ending in "_" (a documented family such as
// CULLY_AUTH_) prefixes some variable the code uses.
func anyPrefix(set map[string]bool, prefix string) bool {
	for n := range set {
		if strings.HasPrefix(n, prefix) && n != prefix {
			return true
		}
	}
	return false
}

func TestDocumentedEnvVarsExistInCode(t *testing.T) {
	root := filepath.Join("..", "..")
	documented := map[string]string{}
	walkText(t, filepath.Join(root, "docs"), func(string, bool) bool { return false }, func(rel string, data []byte) {
		if ext := strings.ToLower(filepath.Ext(rel)); ext != ".md" && ext != ".mdx" {
			return
		}
		for _, m := range cullyVar.FindAllString(string(data), -1) {
			if _, ok := documented[m]; !ok {
				documented[m] = "docs/" + rel
			}
		}
	})
	if len(documented) < 10 {
		t.Fatalf("found only %d CULLY_* names in docs; the scan is not reading them", len(documented))
	}

	inCode := map[string]bool{}
	walkText(t, root, func(rel string, dir bool) bool {
		// docs and the changelog describe variables; they are not evidence the
		// code reads them. This file names the allow-list itself.
		return rel == "docs" || rel == "CHANGELOG.md" || rel == "tests/content/docs_env_test.go"
	}, func(rel string, data []byte) {
		for _, m := range cullyVar.FindAllString(string(data), -1) {
			inCode[m] = true
		}
	})

	var missing []string
	for name, where := range documented {
		if reason, ok := docsOnlyVars[name]; ok {
			if strings.TrimSpace(reason) == "" {
				t.Errorf("allow-list entry %s needs a written reason", name)
			}
			continue
		}
		if inCode[name] || (strings.HasSuffix(name, "_") && anyPrefix(inCode, name)) {
			continue
		}
		missing = append(missing, name+" ("+where+")")
	}
	sort.Strings(missing)
	for _, m := range missing {
		t.Errorf("documented but not found in code: %s; fix the docs, or add it to docsOnlyVars with a reason", m)
	}
	for name := range docsOnlyVars {
		if inCode[name] {
			t.Errorf("allow-list entry %s now appears in code; remove it from docsOnlyVars", name)
		}
		if _, ok := documented[name]; !ok {
			t.Errorf("allow-list entry %s is no longer documented; remove it", name)
		}
	}
}
