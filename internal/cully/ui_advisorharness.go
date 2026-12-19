package cully

import "time"

// uiAdvisorDownFor is how long a harness that failed at account level (signed out, over its usage limit, offline)
// is passed over for the next one, when no default harness was chosen.
const uiAdvisorDownFor = 30 * time.Minute

// markAdvisorDown records that a harness could not be used because of its account, so the next call tries another
// installed one instead of failing the same way every time.
func (m *uiManager) markAdvisorDown(h string) {
	m.advDownMu.Lock()
	defer m.advDownMu.Unlock()
	if m.advDown == nil {
		m.advDown = map[string]time.Time{}
	}
	m.advDown[h] = time.Now()
}

func (m *uiManager) advisorDown(h string) bool {
	m.advDownMu.Lock()
	defer m.advDownMu.Unlock()
	t, ok := m.advDown[h]
	return ok && time.Since(t) < uiAdvisorDownFor
}

// advisorHarness is the program Cully asks when it needs a model itself: drafting an agent or a job, analysing a
// session, advice, the rules interview, the loop's judge and the background workers. It is not always Claude.
//
// An explicit global default wins, including for research; unavailable choices
// fail visibly instead of silently spending tokens through another harness.
// Without a saved default the order is the harness you started Cully with (`cully ui --agent codex`), then Claude, Codex and Cursor, and
// the first one that is installed here wins. A search of the web is asked of Claude or Codex first, because
// Cursor's print mode has no web search; Cursor is used for research only when nothing else is installed.
// When no harness can be found the answer is Claude, so the error the person sees names the usual program.
func (m *uiManager) advisorHarness(research bool) string {
	if h := defaultHarness(); h != "" {
		return h
	}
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
		if m.advisorDown(h) {
			if fallback == "" {
				fallback = h
			}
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
