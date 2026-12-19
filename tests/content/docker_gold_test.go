package content

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// goldFiles returns eval ground-truth files in the repository: the embedded
// retrieval dataset and anything named gold (not golden snapshots) under an evals or testdata path.
func goldFiles(t *testing.T, root string) []string {
	t.Helper()
	gold := []string{"internal/evals/retrieval.json"}
	walkText(t, root, func(string, bool) bool { return false }, func(rel string, _ []byte) {
		low := strings.ToLower(rel)
		if strings.Contains(strings.ReplaceAll(filepath.Base(low), "golden", ""), "gold") && (strings.Contains(low, "eval") || strings.Contains(low, "testdata")) {
			gold = append(gold, rel)
		}
	})
	return gold
}

var (
	composeSource = regexp.MustCompile(`^\s*source:\s*(.+?)\s*$`)
	composeShort  = regexp.MustCompile(`^\s*-\s+([^\s:]+):/\S+`)
	copyFromCtx   = regexp.MustCompile(`^\s*(COPY|ADD)\s+(--\S+\s+)*[^\s]+`)
)

// A task mounts the operator's workspace and state, never the repository.
// Gold data must not be reachable through any Docker task mount.
func TestNoEvalGoldUnderDockerTaskMounts(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	gold := goldFiles(t, root)
	if _, err := os.Stat(filepath.Join(root, gold[0])); err != nil {
		t.Fatalf("known gold file missing, update the test: %v", err)
	}

	composes, _ := filepath.Glob(filepath.Join(root, "deploy", "compose.ui*.yaml"))
	if len(composes) < 3 {
		t.Fatalf("found %d UI compose files; the scan is not reading them", len(composes))
	}
	mounts := 0
	for _, file := range composes {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(raw), "\n") {
			var src string
			if m := composeSource.FindStringSubmatch(line); m != nil {
				src = m[1]
			} else if m := composeShort.FindStringSubmatch(line); m != nil {
				src = m[1]
			} else {
				continue
			}
			mounts++
			// Variables are operator-chosen host paths; only literal paths can
			// point into the repository.
			if strings.Contains(src, "$") || !(strings.HasPrefix(src, ".") || strings.HasPrefix(src, "/") || strings.HasPrefix(src, "~")) {
				continue // variable or named volume
			}
			abs := src
			if !filepath.IsAbs(abs) {
				abs = filepath.Join(filepath.Dir(file), src)
			}
			abs = filepath.Clean(abs)
			for _, g := range gold {
				full := filepath.Join(root, g)
				if full == abs || strings.HasPrefix(full, abs+string(filepath.Separator)) {
					t.Errorf("%s mounts %q, which contains eval gold data %s", filepath.Base(file), src, g)
				}
			}
		}
	}
	if mounts < 5 {
		t.Fatalf("found only %d mounts; the scan is not reading them", mounts)
	}
}

// Images that run tasks must not carry repository sources: the runtime stages
// of Dockerfile.ui may copy only built artifacts from other stages.
func TestDockerUIRuntimeStagesCopyNoRepoContext(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "Dockerfile.ui"))
	if err != nil {
		t.Fatal(err)
	}
	stage, stages := "", 0
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && strings.EqualFold(f[0], "FROM") {
			stages++
			stage = f[len(f)-1]
			if len(f) < 4 || !strings.EqualFold(f[len(f)-2], "AS") {
				stage = ""
			}
			continue
		}
		if stage == "build" || !copyFromCtx.MatchString(line) {
			continue
		}
		if !strings.Contains(line, "--from=") {
			t.Errorf("stage %q copies from the build context: %s", stage, strings.TrimSpace(line))
		}
	}
	if stages < 4 {
		t.Fatalf("parsed %d stages; the scan is not reading Dockerfile.ui", stages)
	}
}
