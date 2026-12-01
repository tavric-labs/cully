package cully

import (
	"os/exec"
	"regexp"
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
	env, secrets := uiClaudeEnv(token)
	cmd.Env = env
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
	defer stdout.Close()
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
	// Claude can emit output before reading stdin. Drain it while sending the
	// first message so a large continuation cannot block both pipes.
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		if err := a.write(prompt); err != nil && !a.isStopped() {
			a.add(uiEvent{Kind: "error", Text: "could not send the task: " + err.Error()})
		}
	}()

	var rejected bool
	var retryAt time.Time
	var retire *time.Timer
	var failedResult, authReported, authFailed bool
	retireAttempt := func() {
		a.mu.Lock()
		a.stdin = nil
		a.mu.Unlock()
		_ = stdin.Close()
		retire = time.AfterFunc(2*time.Second, func() {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		})
	}
	_ = uiScanLines(stdout, 4*1024*1024, func(line []byte) {
		if !retryAt.IsZero() || authFailed {
			return
		}
		p := parseStreamLine(secrets.redactLine(a.tokens.redactLine(line)))
		authReported = authReported || p.AuthError
		if p.TurnDone {
			failedResult = p.Events[0].Failed || p.QuotaError || p.AuthError
			if p.AuthError || failedResult && (authReported || uiClaudeLoginError.MatchString(p.Final)) {
				authFailed = true
				p.TurnDone = false
				retireAttempt()
				a.applyParsed(p)
				return
			}
			authReported = false
		}
		if len(p.Uses) > 0 || p.Cost > 0 {
			hasHistory = true
		}
		if index > 0 {
			if p.Limits != nil {
				rejected = p.Limits.Status == "rejected"
			}
			rejected = rejected || p.QuotaError
			if p.TurnDone {
				if failedResult {
					reset := uiClaudeQuotaReset(p.Final, time.Now())
					if !reset.IsZero() || rejected {
						retryAt = m.claudeRetryTime(index, reset)
						m.markClaudeQuotaRejected(index, retryAt)
						p.TurnDone = false // keep the outstanding input and follow-ups for resumption
						a.setState(uiPreparing)
						retireAttempt()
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
	<-sent
	if retire != nil {
		retire.Stop()
	}
	a.journal(journalEvent{Agent: "claude", Class: journalEnd})
	a.mu.Lock()
	a.cmd, a.stdin = nil, nil
	a.mu.Unlock()

	if a.isStopped() {
		a.setState(uiStopped)
		return false, false
	}
	tail := secrets.redact(stderr.String())
	if authFailed || authReported || (waitErr != nil && uiClaudeLoginError.MatchString(tail)) {
		a.fail(uiClaudeAuthHelp(index, env))
		return false, false
	}
	if index > 0 && retryAt.IsZero() && (waitErr != nil || rejected) {
		reset := uiClaudeQuotaReset(tail, time.Now())
		if !reset.IsZero() || rejected {
			retryAt = m.claudeRetryTime(index, reset)
			m.markClaudeQuotaRejected(index, retryAt)
			a.setState(uiPreparing)
		}
	}
	if !retryAt.IsZero() {
		return true, hasHistory
	}
	if waitErr != nil {
		msg := "claude exited: " + waitErr.Error()
		if tail != "" {
			msg += "\n" + tail
		}
		a.fail(msg)
	} else if failedResult {
		a.setState(uiFailed)
	} else {
		a.setState(uiDone)
	}
	return false, false
}

var uiClaudeLoginError = regexp.MustCompile(`(?im)^(?:not logged in\b|please (?:run /login|log in|sign in)\b|(?:API Error:\s*)?(?:401\b|invalid api key\b|invalid bearer token\b))`)

func uiClaudeAuthHelp(index int, env []string) string {
	if index > 0 {
		return "Claude rejected the subscription token. Update the token file, restart Cully, and retry the task."
	}
	for _, pair := range env {
		name, value, _ := strings.Cut(pair, "=")
		if value != "" && uiClaudeCredential(name) {
			return "Claude rejected its configured credentials. Check the API key or subscription token on the Cully host, then retry the task."
		}
	}
	return "Claude Code needs sign-in. Run claude auth login where Cully runs Claude, then retry the task."
}

// Match CLI and provider quota errors without treating an unrelated error such
// as a full disk quota as a reason to switch accounts.
var uiClaudeQuota = regexp.MustCompile(`(?im)^(?:API Error:\s*429\b|(?:API Error:\s*)?(?:usage limit\b|rate[_ -]limit(?:_error)?\b|too many requests\b|insufficient credits\b|(?:you(?:'ve| have)? (?:hit|reached)|you exceeded) (?:your |the )?[^\n]{0,48}\b(?:limit|quota)\b))`)

func uiClaudeQuotaReset(message string, now time.Time) time.Time {
	if uiClaudeQuota.MatchString(message) {
		_, reset := uiClassifyLimit(message, now)
		return reset
	}
	return time.Time{}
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
