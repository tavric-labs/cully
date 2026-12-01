package cully

import (
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
)

// The caller holds limitMu while making a selection or checking the whole pool.
func (m *uiManager) claudeBlockedUntilLocked(index int, now time.Time) time.Time {
	back := uiClaudeWindowReset(m.accountLimits[index], now)
	if rejected := m.claudeRetryAt[index]; rejected.After(now) && rejected.After(back) {
		return rejected
	}
	return back
}

func (m *uiManager) claudePoolResetLocked(now time.Time) time.Time {
	var first time.Time
	for i := 1; i <= m.cfg.Tokens.count(); i++ {
		back := m.claudeBlockedUntilLocked(i, now)
		if back.IsZero() {
			return time.Time{}
		}
		if first.IsZero() || back.Before(first) {
			first = back
		}
	}
	return first
}

func (m *uiManager) notifyLimitsChangedLocked() {
	if m.limitsChanged != nil {
		close(m.limitsChanged)
		m.limitsChanged = nil
	}
}

func (m *uiManager) markClaudeQuotaRejected(index int, retryAt time.Time) {
	m.limitMu.Lock()
	defer m.limitMu.Unlock()
	if m.claudeRetryAt == nil {
		m.claudeRetryAt = make(map[int]time.Time)
	}
	if retryAt.After(m.claudeRetryAt[index]) {
		m.claudeRetryAt[index] = retryAt
		m.notifyLimitsChangedLocked()
	}
}

func (a *uiAgent) waitForClaudeAccount(m *uiManager) (int, string, bool) {
	if m.cfg.Tokens.count() == 0 {
		return 0, "", !a.isStopped()
	}
	warned := false
	for !a.isStopped() {
		now := time.Now()
		m.limitMu.Lock()
		index, token := m.cfg.Tokens.takeUnless(func(i int) bool {
			return m.claudeBlockedUntilLocked(i, now).After(now)
		})
		if index != 0 {
			m.limitMu.Unlock()
			return index, token, true
		}
		retryAt := m.claudePoolResetLocked(now)
		if m.limitsChanged == nil {
			m.limitsChanged = make(chan struct{})
		}
		changed := m.limitsChanged
		m.limitMu.Unlock()
		if !warned {
			a.add(uiEvent{Kind: "note", Text: "All configured Claude subscription accounts have reached their limits. The task will resume when an account is available."})
			warned = true
		}
		timer := time.NewTimer(time.Until(retryAt))
		select {
		case <-changed:
		case <-timer.C:
		case <-a.stopSignal:
		}
		timer.Stop()
	}
	return 0, "", false
}

func (a *uiAgent) runClaude(m *uiManager, bin string, args []string, prompt string) {
	resumeID, fork := a.req.resumeID, a.req.fork
	a.add(uiEvent{Kind: "user", Text: a.req.Prompt})
	for {
		index, token, ok := a.waitForClaudeAccount(m)
		if !ok {
			a.setState(uiStopped)
			return
		}
		attemptArgs := args
		if resumeID != "" {
			attemptArgs = append(slices.Clone(args), "--resume", resumeID)
			if fork {
				attemptArgs = append(attemptArgs, "--fork-session")
			}
		}
		retry, hasHistory := a.runClaudeAttempt(m, bin, attemptArgs, prompt, index, token)
		if !retry {
			return
		}
		a.mu.Lock()
		unanswered := a.claudeInput
		a.claudeInput, a.pending = nil, 0
		a.openTools, a.openLast = nil, ""
		clear(a.uses)
		if hasHistory && a.sessionID != "" {
			resumeID, fork = a.sessionID, false
		}
		a.mu.Unlock()
		if len(unanswered) > 0 {
			prompt = strings.Join(unanswered, "\n\n")
		}
		const continuation = "Continue the interrupted turn from the conversation and current worktree. Avoid repeating completed actions. The outstanding request is:\n\n"
		if resumeID != "" && !strings.HasPrefix(prompt, continuation) {
			prompt = continuation + prompt
		}
		a.add(uiEvent{Kind: "note", Text: "Claude reached its subscription limit. Cully will continue this task on an available account."})
	}
}

func (a *uiAgent) runClaudeAttempt(m *uiManager, bin string, args []string, prompt string, index int, token string) (retry, hasHistory bool) {
	cmd := exec.Command(bin, args...)
	cmd.Dir = a.worktree
	cmd.Env = uiAgentEnv(token)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		a.fail("stdin: " + err.Error())
		return false, false
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		a.fail("stdout: " + err.Error())
		return false, false
	}
	stderr := &uiTail{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		a.fail("cannot start claude: " + err.Error())
		return false, false
	}
	a.mu.Lock()
	if a.token != index {
		a.limits = nil // figures from the previous account do not carry over
	}
	a.cmd, a.stdin, a.token = cmd, stdin, index
	stopped := a.stopped
	a.mu.Unlock()
	if stopped {
		a.kill()
	}
	a.journal(journalEvent{Agent: "claude", Class: journalStart})
	if err := a.write(prompt); err != nil {
		a.add(uiEvent{Kind: "error", Text: "could not send the task: " + err.Error()})
	}

	var rejected bool
	var retryAt time.Time
	var retire *time.Timer
	_ = uiScanLines(stdout, 4*1024*1024, func(line []byte) {
		if !retryAt.IsZero() {
			return
		}
		p := parseStreamLine(line)
		if len(p.Uses) > 0 || p.Cost > 0 {
			hasHistory = true
		}
		if index > 0 {
			if p.Limits != nil {
				rejected = p.Limits.Status == "rejected"
			}
			rejected = rejected || p.QuotaError
			if p.TurnDone {
				if p.Events[0].Failed || p.QuotaError {
					hit, reset := uiClassifyLimit(p.Final, time.Now())
					if hit || rejected {
						retryAt = m.claudeRetryTime(index, reset)
						m.markClaudeQuotaRejected(index, retryAt)
						p.TurnDone = false // keep the outstanding input and follow-ups for resumption
						a.mu.Lock()
						a.stdin = nil
						a.mu.Unlock()
						a.setState(uiPreparing)
						_ = stdin.Close()
						retire = time.AfterFunc(2*time.Second, func() {
							_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
						})
					}
				} else {
					hasHistory = true
				}
				rejected = false
			}
		}
		a.applyParsed(p)
	}, func(n int) {
		a.add(uiEvent{Kind: "note", Text: "Skipped one line of output from the agent: it was " + uiItoa(n/1024/1024) + " MB, too large to show."})
	})
	waitErr := cmd.Wait()
	if retire != nil {
		retire.Stop()
	}
	a.journal(journalEvent{Agent: "claude", Class: journalEnd})

	if a.isStopped() {
		a.setState(uiStopped)
		return false, false
	}
	tail := stderr.String()
	if index > 0 && retryAt.IsZero() && (waitErr != nil || rejected) {
		hit, reset := uiClassifyLimit(tail, time.Now())
		if hit || rejected {
			retryAt = m.claudeRetryTime(index, reset)
			m.markClaudeQuotaRejected(index, retryAt)
			a.setState(uiPreparing)
		}
	}
	if !retryAt.IsZero() {
		a.mu.Lock()
		a.cmd, a.stdin = nil, nil
		a.mu.Unlock()
		return true, hasHistory
	}
	if waitErr == nil {
		a.setState(uiDone)
	} else {
		msg := "claude exited: " + waitErr.Error()
		if tail != "" {
			msg += "\n" + tail
		}
		a.fail(msg)
	}
	return false, false
}

func (m *uiManager) claudeRetryTime(index int, fallback time.Time) time.Time {
	now := time.Now()
	if limits, ok := m.limitsFor(index); ok {
		if reset := uiClaudeWindowReset(limits, now); !reset.IsZero() {
			return reset
		}
	}
	if fallback.After(now) {
		return fallback
	}
	return now.Add(uiExhaustedDefault)
}
