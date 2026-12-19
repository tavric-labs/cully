package cully

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

func (m *uiManager) runAdvisor(agent, cwd string, research bool, prompt string) (string, error) {
	return m.runAdvisorWith(agent, cwd, advisorRunOptions{Research: research}, prompt)
}

// runAdvisorIsolated runs a prompt built from untrusted text with no Cully memory tools, through the same
// credential selection as runAdvisor.
func (m *uiManager) runAdvisorIsolated(agent, cwd, prompt string) (string, error) {
	return m.runAdvisorWith(agent, cwd, advisorRunOptions{NoMemory: true}, prompt)
}

func (m *uiManager) runAdvisorWith(agent, cwd string, opts advisorRunOptions, prompt string) (string, error) {
	ctx := context.Background()
	opts.ChildEnv = uiAgentEnv("")
	if agent != "claude" {
		return runAdvisorAgentOptions(ctx, agent, cwd, opts, prompt)
	}
	return m.runClaudeJob(ctx, func(ctx context.Context, token string) (string, error) {
		env, secrets := uiClaudeEnv(token)
		opts.ChildEnv = env
		out, err := runAdvisorAgentOptions(ctx, agent, cwd, opts, prompt)
		return secrets.redact(out), err
	})
}

// runClaudeJob uses the same availability and round-robin selection as Claude tasks.
// Background jobs return when the pool is unavailable so other workers can run.
func (m *uiManager) runClaudeJob(ctx context.Context, run func(context.Context, string) (string, error)) (string, error) {
	n := m.cfg.Tokens.count()
	if n == 0 {
		return run(ctx, "")
	}
	var lastErr error
	for i := 0; i < n; i++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		now := time.Now()
		m.limitMu.Lock()
		index, token := m.claudeTakeAccountLocked(now)
		m.limitMu.Unlock()
		if index == 0 {
			break
		}
		out, err := run(ctx, token)
		var failure *advisorProcessError
		if !errors.As(err, &failure) {
			return out, err
		}
		switch failure.Reason {
		case "agent authentication required":
			m.markClaudeTokenRejected(index)
		case "agent usage limit reached":
			m.markClaudeQuotaRejected(index, m.claudeRetryTime(index, failure.RetryAt))
		default:
			return out, err
		}
		if failure.ToolStarted {
			return out, err
		}
		lastErr = err
	}
	m.limitMu.Lock()
	allRejected := m.claudeAllRejectedLocked()
	m.limitMu.Unlock()
	if allRejected {
		return "", &advisorProcessError{Agent: "claude", Reason: "agent authentication required: Claude rejected every configured subscription token", Cause: lastErr}
	}
	return "", &advisorProcessError{Agent: "claude", Reason: "agent usage limit reached: no configured subscription account is available", Cause: lastErr}
}

// claudeJobFailure recognizes only account failures, including those printed with
// a successful exit status. Other results are left to the caller to interpret.
func claudeJobFailure(out string, err error) *advisorProcessError {
	stderr := ""
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		stderr = string(exit.Stderr)
	}
	message := strings.TrimSpace(out) + "\n" + strings.TrimSpace(stderr)
	if uiClaudeLoginError.MatchString(message) || err != nil && advisorFailureReasonWith(err, out) == "agent authentication required" {
		return &advisorProcessError{Agent: "claude", Reason: "agent authentication required", Cause: err}
	}
	if uiClaudeQuota.MatchString(message) || err != nil && advisorFailureReasonWith(err, out) == "agent usage limit reached" {
		return &advisorProcessError{Agent: "claude", Reason: "agent usage limit reached", Cause: err, RetryAt: uiClaudeQuotaReset(message, time.Now())}
	}
	return nil
}

// claudeJobOutput runs a non-interactive Claude command with the selected account.
// A streamed tool call may have already taken effect, so it cannot be replayed.
func (m *uiManager) claudeJobOutput(ctx context.Context, cwd, prompt string, args ...string) ([]byte, error) {
	out, err := m.runClaudeJob(ctx, func(ctx context.Context, token string) (string, error) {
		bin := m.cfg.ClaudeBin
		if bin == "" {
			bin = claudeExecutable()
		}
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir, cmd.Stdin = cwd, strings.NewReader(prompt)
		env, secrets := uiClaudeEnv(token)
		cmd.Env = append(env, "MODEL_HINT_GUARD=1", "CULLY_AGENT=claude")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		cmd.WaitDelay = 2 * time.Second
		raw, err := cmd.Output()
		output := secrets.redact(m.cfg.Tokens.redact(string(raw)))
		if ctx.Err() != nil {
			return output, ctx.Err()
		}
		var final string
		toolStarted, auth, quota := false, false, false
		for line := range strings.SplitSeq(output, "\n") {
			p := parseStreamLine([]byte(line))
			for _, use := range p.Uses {
				toolStarted = toolStarted || use.Name != "ToolSearch"
			}
			auth = auth || p.AuthError
			quota = quota || p.QuotaError
			if p.TurnDone && len(p.Events) > 0 && p.Events[0].Failed && p.Final != "" {
				final = p.Final
			}
		}
		if final == "" {
			final = clipAdvisorOutput([]byte(output))
		}
		failure := claudeJobFailure(final, err)
		if failure == nil && auth {
			failure = &advisorProcessError{Agent: "claude", Reason: "agent authentication required", Cause: err}
		}
		if failure == nil && quota {
			failure = &advisorProcessError{Agent: "claude", Reason: "agent usage limit reached", Cause: err}
		}
		if failure != nil {
			failure.ToolStarted = toolStarted
			return output, failure
		}
		return output, err
	})
	return []byte(out), err
}
