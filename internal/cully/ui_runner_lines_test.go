package cully

import (
	"strings"
	"testing"
)

func TestScanLinesDropsOversizedLineAndKeepsReading(t *testing.T) {
	in := "one\n" + strings.Repeat("x", 300_000) + "\ntwo\n\nlast-without-newline"
	var got []string
	var dropped []int
	err := uiScanLines(strings.NewReader(in), 100_000, func(b []byte) { got = append(got, string(b)) }, func(n int) { dropped = append(dropped, n) })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "|") != "one|two||last-without-newline" || len(dropped) != 1 || dropped[0] != 300_000 {
		t.Fatalf("got %q dropped %v", got, dropped)
	}
}

// A harness that prints one line larger than the limit must not leave the task busy for ever: the rest of
// the output is still read, so its next result arrives.
func TestOversizedLineDoesNotHangTask(t *testing.T) {
	script := uiWriteScript(t, `#!/bin/bash
echo '{"type":"system","subtype":"init","session_id":"s1"}'
head -c 6000000 /dev/zero | tr '\0' 'A'
echo
echo '{"type":"assistant","message":{"content":[{"type":"text","text":"after the big line"}]}}'
echo '{"type":"result","subtype":"success","result":"done","session_id":"s1"}'
cat >/dev/null
`)
	m, repo, _ := uiTestManager(t, script, "tok-aaa1")
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, "waiting")
	found := false
	for _, ev := range a.allEvents() {
		if strings.Contains(ev.Text, "after the big line") {
			found = true
		}
	}
	if !found {
		t.Fatal("the text after the oversized line never arrived")
	}
}

// Parallel calls: every tool event and its result carry the harness's call id, so the browser closes the row that
// was answered instead of guessing the newest one.
func TestParseStreamLineCarriesToolCallIDs(t *testing.T) {
	call := parseStreamLine([]byte(`{"type":"assistant","message":{"content":[` +
		`{"type":"tool_use","id":"toolu_a","name":"Read","input":{"file_path":"a.go"}},` +
		`{"type":"tool_use","id":"toolu_b","name":"Read","input":{"file_path":"b.go"}}]}}`))
	if len(call.Events) != 2 || call.Events[0].ID != "toolu_a" || call.Events[1].ID != "toolu_b" {
		t.Fatalf("tool events lost their call ids: %+v", call.Events)
	}
	res := parseStreamLine([]byte(`{"type":"user","message":{"content":[` +
		`{"type":"tool_result","tool_use_id":"toolu_b","content":"ok"},` +
		`{"type":"tool_result","tool_use_id":"toolu_a","content":"ok"}]}}`))
	if len(res.Events) != 2 || res.Events[0].ID != "toolu_b" || res.Events[1].ID != "toolu_a" {
		t.Fatalf("tool results lost their call ids: %+v", res.Events)
	}
}
