package cullyskill

import (
	"regexp"
	"strings"
	"testing"
)

// The canonical skill must stay portable: a frontmatter block with a
// lowercase-hyphen name that matches its folder and a non-empty description.
func TestSkillFrontmatterPortable(t *testing.T) {
	if !strings.HasPrefix(Content, "---\n") {
		t.Fatal("SKILL.md must start with a --- frontmatter block")
	}
	end := strings.Index(Content[4:], "\n---")
	if end < 0 {
		t.Fatal("SKILL.md frontmatter is not closed with ---")
	}
	fields := map[string]string{}
	for _, line := range strings.Split(Content[4:4+end], "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && !strings.HasPrefix(line, " ") {
			fields[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	if !regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`).MatchString(fields["name"]) || len(fields["name"]) > 64 {
		t.Fatalf("invalid skill name %q", fields["name"])
	}
	if fields["name"] != "cully" {
		t.Fatalf("name %q must match the skills/cully folder", fields["name"])
	}
	if d := fields["description"]; d == "" || len(d) > 1024 {
		t.Fatalf("description must be 1-1024 characters, got %d", len(d))
	}
}

// Only SKILL.md is embedded and installed, so it must not link to files that
// would be missing from an installed copy.
func TestSkillHasNoDanglingLocalLinks(t *testing.T) {
	for _, m := range regexp.MustCompile(`\]\(([^)]+)\)`).FindAllStringSubmatch(Content, -1) {
		if l := m[1]; !strings.Contains(l, "://") && !strings.HasPrefix(l, "#") && !strings.HasPrefix(l, "mailto:") {
			t.Errorf("SKILL.md links to a file that is not installed: %s", l)
		}
	}
	for _, dir := range []string{"references/", "agents/"} {
		if strings.Contains(Content, dir) {
			t.Errorf("SKILL.md references %s, which is not installed", dir)
		}
	}
}
