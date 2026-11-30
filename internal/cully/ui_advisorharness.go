package cully

// advisorHarness is the program Cully asks when it needs a model itself: drafting an agent or a job, analysing a
// session, advice, the rules interview, the loop's judge and the background workers. It is not always Claude.
//
// The order is the harness you started Cully with (`cully ui --agent codex`), then Claude, Codex and Cursor, and
// the first one that is installed here wins. A search of the web is asked of Claude or Codex first, because
// Cursor's print mode has no web search; Cursor is used for research only when nothing else is installed.
// When no harness can be found the answer is Claude, so the error the person sees names the usual program.
func (m *uiManager) advisorHarness(research bool) string {
	order := append(append([]string(nil), m.launchAgents...), "claude", "codex", "cursor")
	seen := map[string]bool{}
	fallback := ""
	for _, h := range order {
		if seen[h] || (h != "claude" && h != "codex" && h != "cursor") {
			continue
		}
		seen[h] = true
		if !uiJudgeInstalled(h) {
			continue
		}
		if research && h == "cursor" {
			if fallback == "" {
				fallback = h
			}
			continue
		}
		return h
	}
	if fallback != "" {
		return fallback
	}
	return "claude"
}
