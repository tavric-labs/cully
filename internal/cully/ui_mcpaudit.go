package cully

import (
	"net/http"
	"sort"
	"strings"
	"time"
)

// The MCP audit: for each MCP server the person has set up, what it costs on every request (its tool
// descriptions travel with each one) against how often their sessions actually called it. Research on
// MCP servers (tool descriptions are re-sent on every request, and unused or poorly described tools cost
// tokens and can confuse tool choice) is why a server nobody calls is worth switching off for tasks that
// do not need it. It reads only counts from the session library and tool names from the harness setup.
// Nothing is changed; the answer is advice.

const (
	uiMCPAuditDays      = 30
	uiMCPTokensPerTool  = 150 // when a tool's description is not known: a typical name, description and schema
	uiMCPMinSessions    = 10  // sessions to look at before saying a server is unused
	uiMCPRarelyPerWeek  = 1.0 // fewer calls a week than this is "rarely"
	uiMCPTokensPerChars = 4
)

// uiMCPServerOfTool names the MCP server a tool belongs to: Claude Code writes mcp__server__tool.
func uiMCPServerOfTool(name string) string {
	rest, ok := strings.CutPrefix(name, "mcp__")
	if !ok {
		return ""
	}
	server, _, _ := strings.Cut(rest, "__")
	return server
}

func (f *uiSessionFacts) noteMCP(server string) {
	if server == "" {
		return
	}
	if f.MCPCalls == nil {
		f.MCPCalls = map[string]int{}
	}
	f.MCPCalls[server]++
}

type uiMCPAuditRow struct {
	Server   string `json:"server"`
	Harness  string `json:"harness"`
	Tools    int    `json:"tools"`
	Tokens   int    `json:"tokens"`   // estimated tokens its tool descriptions add to every request
	Exact    bool   `json:"exact"`    // from the real descriptions rather than an estimate
	Calls    int    `json:"calls"`    // calls in the window
	Sessions int    `json:"sessions"` // sessions that called it
	Verdict  string `json:"verdict"`  // unused, rare or used
	Advice   string `json:"advice"`
}

type uiMCPAudit struct {
	Days     int             `json:"days"`
	Sessions int             `json:"sessions"` // sessions in the window
	Rows     []uiMCPAuditRow `json:"rows"`
	Saving   int             `json:"saving"` // tokens a request would save without the unused ones
	Note     string          `json:"note,omitempty"`
}

func uiToolDetailTokens(ts []uiToolDetail) int {
	n := 0
	for _, t := range ts {
		n += len(t.Name) + len(t.Description)
		for _, p := range t.Params {
			n += len(p.Name) + len(p.Type) + len(p.Description) + 8
		}
		n += 20
	}
	return n / uiMCPTokensPerChars
}

func uiMCPVerdict(calls, sessions, window int, days int) (string, string) {
	switch {
	case calls == 0 && window >= uiMCPMinSessions:
		return "unused", "No session called it in the last " + uiItoa(days) + " days. Switch it off for tasks that do not need it."
	case calls == 0:
		return "unknown", "Not enough sessions yet to say. Cully looks again as more are recorded."
	case float64(calls)/(float64(days)/7) < uiMCPRarelyPerWeek:
		return "rare", "Called " + uiItoa(calls) + " times in " + uiItoa(days) + " days. Load it only for tasks that use it."
	}
	return "used", "Used in " + uiItoa(sessions) + " sessions. Worth its cost."
}

// mcpAudit joins what each server costs with how much it was used. Usage comes from the session library, so
// it covers every harness whose sessions were scanned (Claude Code and Codex name their MCP calls).
func (m *uiManager) mcpAudit() uiMCPAudit {
	out := uiMCPAudit{Days: uiMCPAuditDays, Rows: []uiMCPAuditRow{}}
	cut := time.Now().AddDate(0, 0, -uiMCPAuditDays)
	calls, sess := map[string]int{}, map[string]int{}
	m.idxMu.Lock()
	m.loadIndexLocked()
	for _, e := range m.index.Sessions {
		if e.Updated.Before(cut) || uiHidden(e.Cwd, m.cfg.HideSessionsIn) || uiIsCullyCall(e) {
			continue
		}
		out.Sessions++
		for s, n := range e.MCPCalls {
			calls[s] += n
			sess[s]++
		}
	}
	m.idxMu.Unlock()
	catalog := uiReadCatalog()
	seen := map[string]bool{}
	for _, agent := range []string{"claude", "codex", "cursor"} {
		if !uiKnownAgent(agent) {
			continue
		}
		for _, s := range m.harnessInfo(agent).MCP {
			key := agent + "/" + s.Name
			if seen[key] {
				continue
			}
			seen[key] = true
			row := uiMCPAuditRow{Server: s.Name, Harness: agent, Tools: s.Tools, Calls: calls[s.Name], Sessions: sess[s.Name]}
			if ds, ok := catalog[s.Name]; ok && len(ds) > 0 {
				row.Tools, row.Tokens, row.Exact = len(ds), uiToolDetailTokens(ds), true
			} else {
				row.Tokens = s.Tools * uiMCPTokensPerTool
			}
			row.Verdict, row.Advice = uiMCPVerdict(row.Calls, row.Sessions, out.Sessions, uiMCPAuditDays)
			if row.Tools == 0 && !row.Exact {
				row.Advice += " Its tools are not known yet; start a task so Cully can count them."
			}
			if row.Verdict == "unused" {
				out.Saving += row.Tokens
			}
			out.Rows = append(out.Rows, row)
		}
	}
	rank := map[string]int{"unused": 0, "rare": 1, "unknown": 2, "used": 3}
	sort.SliceStable(out.Rows, func(i, j int) bool {
		a, b := out.Rows[i], out.Rows[j]
		if rank[a.Verdict] != rank[b.Verdict] {
			return rank[a.Verdict] < rank[b.Verdict]
		}
		return a.Tokens > b.Tokens
	})
	if out.Sessions < uiMCPMinSessions {
		out.Note = "Only " + uiItoa(out.Sessions) + " sessions in the last " + uiItoa(uiMCPAuditDays) + " days are recorded, so the verdicts are tentative."
	}
	return out
}

func (s *uiServer) mcpAuditGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.mcpAudit())
}
