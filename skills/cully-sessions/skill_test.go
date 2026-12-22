package cullysessionsskill

import (
	"regexp"
	"strings"
	"testing"
)

// The embedded skill must be non-empty and keep portable frontmatter whose
// name matches its folder.
func TestSkillEmbedHasPortableFrontmatter(t *testing.T) {
	if strings.TrimSpace(Content) == "" {
		t.Fatal("embedded SKILL.md is empty")
	}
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
	if !regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`).MatchString(fields["name"]) || fields["name"] != "cully-sessions" {
		t.Fatalf("skill name %q must be lowercase-hyphen and match the skills/cully-sessions folder", fields["name"])
	}
	if fields["description"] == "" {
		t.Fatal("skill description is empty")
	}
	if strings.TrimSpace(Content[4+end+4:]) == "" {
		t.Fatal("skill has frontmatter but no body")
	}
}
