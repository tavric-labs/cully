package cully

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Counting a Codex rollout the way scanTranscript counts a Claude transcript:
// requests, tool calls by tool, files changed (from apply_patch), test runs and
// working time. A command that failed is recognised by the exit code Codex
// prints in its output.

var uiCodexExit = regexp.MustCompile(`(?i)(?:process exited with code|exit code)[: ]+(\d+)`)

var uiPatchFile = regexp.MustCompile(`(?m)^\*\*\* (?:Update|Add|Delete) File: (.+)$`)

type uiCodexRec struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Payload   struct {
		Type      string          `json:"type"`
		Role      string          `json:"role"`
		Name      string          `json:"name"`
		Input     string          `json:"input"`
		Arguments string          `json:"arguments"`
		Content   json.RawMessage `json:"content"`
		CallID    string          `json:"call_id"`
		Output    json.RawMessage `json:"output"`
		// event_msg records: an error carries its message; token_count carries the account's windows.
		Message string `json:"message"`
		// item_completed events carry a finished MCP call with the server it went to.
		Item struct {
			Type   string `json:"type"`
			Server string `json:"server"`
		} `json:"item"`
		Limits *struct {
			Primary   *uiCodexLimitWin `json:"primary"`
			Secondary *uiCodexLimitWin `json:"secondary"`
		} `json:"rate_limits"`
	} `json:"payload"`
}

func uiCodexText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

func scanCodex(path string, withDigest bool, capture ...*uiSessionActivity) (uiSessionFacts, uiDigest, bool) {
	f, err := os.Open(path)
	if err != nil {
		return uiSessionFacts{}, uiDigest{}, false
	}
	defer f.Close()
	var facts uiSessionFacts
	activity := uiActivityCapture(capture)
	var dg uiDigest
	files := map[string]struct{}{}
	var prev time.Time
	last, run, sinceCheck := "", 0, false
	hashes, fails := map[string]string{}, map[string]int{}
	r := bufio.NewReaderSize(f, 256<<10)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			var rec uiCodexRec
			if json.Unmarshal(line, &rec) == nil {
				if t := uiParseTime(rec.Timestamp); !t.IsZero() {
					if !prev.IsZero() && t.After(prev) && t.Sub(prev) <= uiIdleGap {
						facts.ActiveSec += int(t.Sub(prev).Seconds())
					}
					prev = t
				}
				if rec.Type == "event_msg" {
					uiCodexLimitRecord(&dg, rec, prev)
					if rec.Payload.Type == "item_completed" && rec.Payload.Item.Type == "McpToolCall" {
						facts.noteMCP(rec.Payload.Item.Server)
					}
				}
				if rec.Type == "response_item" {
					p := rec.Payload
					switch p.Type {
					case "message":
						text := strings.TrimSpace(uiCodexText(p.Content))
						if p.Role == "user" && text != "" && !strings.HasPrefix(text, "<") {
							facts.Turns++
							if withDigest {
								dg.request(text)
							}
						}
						if p.Role == "assistant" && withDigest && text != "" {
							dg.reply(text)
						}
					case "function_call_output", "custom_tool_call_output":
						m := uiCodexExit.FindStringSubmatch(uiCodexText(p.Output))
						failed := m != nil && m[1] != "0"
						dg.noteResult(p.CallID, failed, m != nil)
						activity.result(p.CallID, failed)
						if failed {
							facts.Errors++
							if h, ok := hashes[p.CallID]; ok {
								fails[h]++
								if fails[h] > facts.MaxFailRepeat {
									facts.MaxFailRepeat = fails[h]
								}
							}
						}
					case "function_call", "custom_tool_call":
						facts.Tools++
						if facts.ToolNames == nil {
							facts.ToolNames = map[string]int{}
						}
						facts.ToolNames[p.Name]++
						activity.call(p.CallID, p.Name, rec.Timestamp, uiCodexParams(p.Input, p.Arguments))
						dg.noteCall(p.CallID, uiCallKindCodex(p.Input+p.Arguments))
						body := p.Input + p.Arguments
						hash := p.Name + "|" + body
						if p.CallID != "" {
							hashes[p.CallID] = hash
						}
						if hash == last {
							run++
						} else {
							last, run = hash, 1
						}
						if run > facts.MaxRepeat {
							facts.MaxRepeat = run
						}
						if strings.Contains(body, "apply_patch") || strings.Contains(body, "*** Begin Patch") {
							facts.Edits++
							activity.classify("edit")
							sinceCheck = true
							for _, m := range uiPatchFile.FindAllStringSubmatch(body, -1) {
								files[strings.TrimSpace(m[1])] = struct{}{}
							}
						}
						if uiCheckCommand.MatchString(uiCodexCommandText(body)) {
							facts.Checks++
							activity.classify("verification")
							sinceCheck = false
						}
					}
				}
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return facts, dg, false
			}
			break
		}
	}
	activity.setFiles(files)
	facts.Files = len(files)
	facts.FocusFile = uiFocusFile(files)
	facts.Unverified = facts.Edits > 0 && sinceCheck
	if withDigest {
		for p := range files {
			dg.Files = append(dg.Files, p)
		}
		sort.Strings(dg.Files)
		if len(dg.Files) > 15 {
			dg.Files = dg.Files[:15]
		}
	}
	return facts, dg, true
}

// uiScanAgent counts a session file of any supported harness.
func uiScanAgent(agent, path string, withDigest bool, capture ...*uiSessionActivity) (uiSessionFacts, uiDigest, bool) {
	switch agent {
	case "codex":
		return scanCodex(path, withDigest, capture...)
	case "cursor":
		return scanCursor(path, withDigest, capture...)
	}
	return scanTranscript(path, withDigest, capture...)
}

// uiSessionIDFromFile reads a session's id from its file name: a Claude
// transcript is named by it, a Codex rollout ends with it.
func uiSessionIDFromFile(path string) string {
	n := strings.TrimSuffix(baseName(path), ".jsonl")
	if len(n) >= 36 && uiSessionID.MatchString(n[len(n)-36:]) {
		return n[len(n)-36:]
	}
	return n
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// uiCodexCommandText loosens the quoting around a command that Codex wraps in
// script, so a test command is recognised the way it is in a plain shell line.
func uiCodexCommandText(body string) string {
	return strings.NewReplacer(`"`, " ", `'`, " ", "(", " ", ")", " ", "{", " ", "}", " ", "`", " ").Replace(body)
}

// uiCodexParams returns a Codex call's arguments, indented when they are JSON.
func uiCodexParams(input, arguments string) string {
	raw := strings.TrimSpace(input + arguments)
	var v any
	if json.Unmarshal([]byte(raw), &v) == nil {
		return uiPrettyParams(v)
	}
	return uiRedactParamsText(raw)
}

// uiCodexLimitWin is one rate-limit window of a token_count record, as snapshot.go reads it, plus the
// seconds-until-reset spelling some versions use.
type uiCodexLimitWin struct {
	UsedPercent     float64 `json:"used_percent"`
	ResetsAt        int64   `json:"resets_at"`
	ResetsInSeconds int64   `json:"resets_in_seconds"`
}

// uiCodexLimitRecord notices a usage limit in the event records of a Codex rollout: an error event whose
// message reads as a limit, or a token_count whose window is used up. The shapes are Codex's own (an
// event_msg of type error with a message, and rate_limits.primary/secondary with used_percent); the
// message is judged by the same patterns that judge a live task's errors. A token_count with room left
// in every window lifts a limit noted earlier by a window, since the account is usable again.
func uiCodexLimitRecord(dg *uiDigest, rec uiCodexRec, at time.Time) {
	p := rec.Payload
	switch p.Type {
	case "error":
		if hit, until := uiClassifyLimit(p.Message, uiFirstTime(at, time.Now())); hit {
			dg.noteLimit(p.Message, until)
		}
	case "token_count":
		if p.Limits == nil {
			return
		}
		var until time.Time
		full := false
		for _, w := range []*uiCodexLimitWin{p.Limits.Primary, p.Limits.Secondary} {
			if w == nil || w.UsedPercent < 100 {
				continue
			}
			full = true
			t := time.Unix(w.ResetsAt, 0)
			if w.ResetsAt == 0 && w.ResetsInSeconds > 0 {
				t = uiFirstTime(at, time.Now()).Add(time.Duration(w.ResetsInSeconds) * time.Second)
			} else if w.ResetsAt == 0 {
				t = time.Time{}
			}
			if until.IsZero() || t.After(until) {
				until = t
			}
		}
		if full {
			dg.noteLimit("A usage window is at 100 percent", until)
		} else if dg.Tail.Limit && dg.Tail.LimitNote == "A usage window is at 100 percent" {
			dg.Tail.Limit, dg.Tail.LimitNote, dg.Tail.LimitUntil = false, "", 0
		}
	}
}

func uiFirstTime(a, b time.Time) time.Time {
	if !a.IsZero() {
		return a
	}
	return b
}
