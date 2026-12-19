package cully

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	teamHistoryQuestion = 300
	teamHistoryReply    = 220
	teamHistoryMax      = 3000
)

// teamHistorySummary is the concise record kept when the person asks to save a
// discussion: the question, who said what in a line each, and where teammates
// disagreed. It is never the full replies and never any transcript.
func (m *uiManager) teamHistorySummary(d TeamDiscussion) string {
	var b strings.Builder
	b.WriteString("Team discussion. Question: " + m.outText(oneLine(d.Question), teamHistoryQuestion) + "\n")
	for i, r := range d.Replies {
		if i >= teamMaxTeammates {
			break
		}
		name := m.outText(oneLine(r.Teammate), teamMaxName)
		switch {
		case r.Declined:
			owner := ""
			if r.Owner != "" {
				owner = " (owner: @" + m.outText(oneLine(r.Owner), teamMaxName) + ")"
			}
			fmt.Fprintf(&b, "- @%s declined as out of scope%s\n", name, owner)
		case r.Skipped != "" || r.Error != "" || strings.TrimSpace(r.Text) == "":
			continue // nothing was said
		default:
			fmt.Fprintf(&b, "- @%s: %s\n", name, m.outText(oneLine(r.Text), teamHistoryReply))
		}
	}
	for i, c := range d.Disagreements {
		if i >= 5 {
			break
		}
		names := make([]string, 0, len(c.Names))
		for j, n := range c.Names {
			if j >= teamMaxTeammates {
				break
			}
			names = append(names, "@"+m.outText(oneLine(n), teamMaxName))
		}
		fmt.Fprintf(&b, "Disagreement: %s (%s)\n", m.outText(oneLine(c.Topic), 160), strings.Join(names, ", "))
	}
	return strings.TrimSpace(m.outBlock(b.String(), teamHistoryMax))
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// teamSaveHistory writes the summary to the owner's memory through the same
// path the UI's other saves use. Only the explicit history request calls it.
func (m *uiManager) teamSaveHistory(d TeamDiscussion) error {
	if strings.TrimSpace(d.Question) == "" || len(d.Replies) == 0 {
		return errors.New("nothing to save: the discussion has no question or replies")
	}
	if m.syncMode() != "mcp" {
		return errors.New("Cully memory is not connected, so nothing was saved")
	}
	args := map[string]any{
		"summary":     m.teamHistorySummary(d),
		"assistant":   "claude",
		"entry_type":  "decision",
		"occurred_at": time.Now().UTC().Format(time.RFC3339),
	}
	b, _ := json.Marshal(args)
	if !m.outboundOK(string(b)) {
		return errors.New("the summary failed the safety check and was not saved")
	}
	if err := uiCullyToolCall(m, m.syncCwd(), "cully_log", string(b)); err != nil {
		return errors.New("memory did not accept the save: " + err.Error())
	}
	return nil
}
