package cully

// Free nudges in the task chat. When a turn ends, Cully looks at counts it already keeps (no model, no tokens)
// and, for the two signs that most often mean a session is going wrong, says so once: a command that keeps
// failing the same way, and edits that nothing has checked. Failures start early and go unnoticed (Failure as a
// Process, 2026); the cheapest moment to say so is while the task is still running. The Advisor stays for
// anything that needs judgement.

const (
	uiNudgeLoops = 2 // repeated failing commands before the first nudge
	uiNudgeEdits = 4 // edits with no check after them before the nudge
)

// uiNudgeFor returns the nudge a task's counts call for, as a key (so each shows once) and the text. Empty when none.
func uiNudgeFor(loops, editsSinceCheck, checks int) (key, text string) {
	switch {
	case loops >= uiNudgeLoops:
		return "loop", "Cully noticed: the same command has failed " + uiItoa(loops) + " times. Another try is unlikely to help; ask the agent to say what it thinks is wrong, or ask one of your agents with @name."
	case editsSinceCheck >= uiNudgeEdits && checks == 0:
		return "unverified", "Cully noticed: " + uiItoa(editsSinceCheck) + " edits and no test or check has run yet. Ask the agent to run the project's checks before it does more."
	case editsSinceCheck >= uiNudgeEdits*2:
		return "unverified-late", "Cully noticed: " + uiItoa(editsSinceCheck) + " edits since the last check. Ask the agent to run the checks again."
	}
	return "", ""
}

// nudge posts at most one note of each kind per task.
func (a *uiAgent) nudge() {
	if !uiLive(a.snapshot().State) {
		return
	}
	s := a.summary()
	key, text := uiNudgeFor(s.Loops, s.EditsSinceCheck, s.Checks.Passed+s.Checks.Failed)
	if key == "" {
		return
	}
	a.mu.Lock()
	if a.nudged == nil {
		a.nudged = map[string]bool{}
	}
	if a.nudged[key] {
		a.mu.Unlock()
		return
	}
	a.nudged[key] = true
	a.mu.Unlock()
	a.add(uiEvent{Kind: "note", Text: text})
}
