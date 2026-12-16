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
