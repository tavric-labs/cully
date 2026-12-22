package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// These targets feed untrusted JSON and text to the parsers. `go test` runs the
// seeds as ordinary tests; run `go test -fuzz=FuzzX -fuzztime=20s` to explore.

func FuzzParseStreamLine(f *testing.F) {
	for _, s := range []string{
		``, `{`, `null`, `[]`, `{"type":"system","subtype":"init","model":"m","session_id":"s"}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"hi"},{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"x"}]}]}}`,
		`{"type":"result","usage":{"input_tokens":1e999,"output_tokens":-1}}`,
		`{"type":"assistant","message":{"content":"plain"}}`,
		`{"type":"assistant","message":{"content":[null,1,"x",{"type":7}]}}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, line []byte) {
		out := parseStreamLine(line)
		if out.Uses == nil {
			t.Fatal("Uses map must never be nil")
		}
	})
}

func FuzzNormalizeCodexLine(f *testing.F) {
	for _, s := range []string{
		``, `{`, `{}`, `{"type":"response_item"}`,
		`{"type":"response_item","payload":{"type":"function_call","name":"functions.shell","call_id":"c1","arguments":"{\"command\":[\"ls\"]}"}}`,
		`{"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"{\"output\":\"ok\"}"}}`,
		`{"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":42}}`,
		`{"type":"response_item","payload":{"type":"custom_tool_call","name":"spawn_agent","call_id":"c2","input":"x"}}`,
		`{"type":"response_item","payload":{"type":"local_shell_call","call_id":"c3","arguments":"not json"}}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, line []byte) {
		_ = normalizeCodexLine(line)
	})
}

func FuzzParseApplyPlan(f *testing.F) {
	for _, s := range []string{
		``, `{}`, `no json`, `}{`, `prose {"summary":"s"} trailing`,
		"```json\n{\"summary\":\"s\",\"shell_commands\":[\"echo\"],\"mcp_servers\":{\"a\":{\"command\":\"x\"}}}\n```",
		`{"summary":1}`, `{"shell_commands":"x"}`, `{"mcp_servers":[]}`, `{"skill_name":"../../etc","skill_content":"x"}`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, out string) {
		plan, err := parseApplyPlan(out)
		if err == nil && plan.Summary == "" {
			t.Fatal("a parsed plan must always have a summary")
		}
		if err == nil {
			_ = manualSteps(plan)
		}
	})
}

func FuzzTailEntries(f *testing.F) {
	for _, s := range []string{
		"", "\n", "not json\n", "{\"type\":\"user\"}\n{\"type\":\"assistant\",\"message\":{\"content\":\"x\"}}\n",
		"{\"message\":{\"content\":[{\"type\":\"tool_use\",\"name\":\"Bash\"}]}}", "{\"message\":{\"content\":7}}\n\r\n{",
	} {
		f.Add(s, 3)
	}
	dir := f.TempDir()
	f.Fuzz(func(t *testing.T, body string, max int) {
		if max > 64 {
			max = 64
		}
		p := filepath.Join(dir, "t.jsonl")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		got := tailEntries(p, max)
		if max > 0 && len(got) > max {
			t.Fatalf("returned %d entries for max %d", len(got), max)
		}
	})
}

func FuzzTeamFile(f *testing.F) {
	for _, s := range []string{"alice", "../../etc/passwd", "", "a/b", `a\b`, "..", "A", "a\x00b", "é", strings.Repeat("a", 40), "invalid-name"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		p := teamFile(name)
		if filepath.Dir(p) != teamDir() {
			t.Fatalf("teamFile(%q) = %q escapes the team directory", name, p)
		}
		if !strings.HasSuffix(p, ".json") {
			t.Fatalf("teamFile(%q) = %q is not a .json file", name, p)
		}
	})
}

func FuzzValidateTeammate(f *testing.F) {
	f.Add("alice", "dev", "goal", "voice", "claude", "do things", "pr_opened")
	f.Add("", "", "", "", "", "", "")
	f.Add("A b", "r", "g", "v", "a\x00", "resp\x00", "nope")
	f.Add("x", strings.Repeat("r", 300), "", "", "", "r", "pr_opened")
	f.Fuzz(func(t *testing.T, name, role, goal, voice, agent, resp, watch string) {
		tm := &Teammate{Name: name, Role: role, Goal: goal, Voice: voice, Agent: agent, Responsibility: resp, Watches: []string{watch}}
		if err := validateTeammate(tm); err != nil {
			return
		}
		if !teamNameRE.MatchString(tm.Name) {
			t.Fatalf("accepted name %q", tm.Name)
		}
		if strings.ContainsRune(tm.Responsibility, 0) || strings.ContainsRune(tm.Role, 0) {
			t.Fatal("accepted NUL")
		}
		if filepath.Dir(teamFile(tm.Name)) != teamDir() {
			t.Fatal("accepted name escapes team dir")
		}
	})
}

func FuzzParseMentions(f *testing.F) {
	for _, s := range []string{"", "@alice hi", "@ALICE @alice @bob", "@@alice", "hi@alice.com", "@alice-_1 x", "\x00@alice\xff"} {
		f.Add(s)
	}
	roster := []Teammate{{Name: "alice"}, {Name: "bob"}}
	f.Fuzz(func(t *testing.T, text string) {
		names, cleaned := parseMentions(text, roster)
		seen := map[string]bool{}
		for _, n := range names {
			if n != "alice" && n != "bob" {
				t.Fatalf("unknown mention %q", n)
			}
			if seen[n] {
				t.Fatalf("duplicate mention %q", n)
			}
			seen[n] = true
		}
		if utf8.ValidString(text) && !utf8.ValidString(cleaned) {
			t.Fatal("cleaning broke valid UTF-8")
		}
		if cleaned != strings.Join(strings.Fields(cleaned), " ") {
			t.Fatal("cleaned text is not whitespace-normalized")
		}
		if j := teamJaccard(text, cleaned); j < 0 || j > 1 {
			t.Fatalf("jaccard out of range: %v", j)
		}
	})
}
