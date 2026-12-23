package cully

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// The relay client runs inside `cully ui` on the machine that runs the agents. It connects out to
// a relay, so the machine needs no open port. It collects the app's commands and runs them as the
// webhook does, and keeps the relay's copy of the task list and events current.

const (
	relayClientWait     = 25 // seconds the relay may hold a command request open
	relayPushEvery      = 3 * time.Second
	relayPushHeartbeat  = 20 * time.Second
	relayPushDetails    = 15
	relayClientRemember = time.Hour
)

type relayResult struct {
	taskID, err string
	at          time.Time
}

type relayClient struct {
	base, token, name string
	m                 *uiManager
	hc                *http.Client
	logf              func(format string, args ...any)
	kick              chan struct{}

	mu      sync.Mutex
	results map[string]relayResult // by command id, so a command offered twice runs once
	online  bool
}

// runRelayClient blocks until ctx ends.
func runRelayClient(ctx context.Context, m *uiManager, base, token, name string, logf func(string, ...any)) {
	c := &relayClient{base: strings.TrimRight(base, "/"), token: token, name: url.QueryEscape(name), m: m, hc: &http.Client{}, logf: logf,
		kick: make(chan struct{}, 1), results: map[string]relayResult{}}
	go c.pushLoop(ctx)
	c.commandLoop(ctx)
}

func (c *relayClient) call(ctx context.Context, method, path string, body any, timeout time.Duration) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.hc.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	res.Body = &cancelBody{ReadCloser: res.Body, cancel: cancel}
	return res, nil
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error { err := b.ReadCloser.Close(); b.cancel(); return err }

func (c *relayClient) setOnline(on bool, why string) {
	c.mu.Lock()
	changed := c.online != on
	c.online = on
	c.mu.Unlock()
	if changed {
		if on {
			c.logf("relay: connected to %s", c.base)
		} else {
			c.logf("relay: %s", why)
		}
	}
}

func (c *relayClient) commandLoop(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		res, err := c.call(ctx, http.MethodGet, fmt.Sprintf("/relay/commands?host=%s&wait=%d", c.name, relayClientWait), nil, (relayClientWait+15)*time.Second)
		var cmds []relayCommand
		if err == nil {
			if res.StatusCode != http.StatusOK {
				err = fmt.Errorf("the relay answered %d", res.StatusCode)
			} else {
				err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&cmds)
			}
			res.Body.Close()
		}
		if err != nil {
			c.setOnline(false, "cannot reach the relay: "+err.Error())
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 30*time.Second)
			continue
		}
		backoff = time.Second
		c.setOnline(true, "")
		for _, cmd := range cmds {
			c.run(ctx, cmd)
		}
	}
}

// run executes one command and reports the outcome. A command offered again after its first
// acknowledgement was lost reports the same outcome without running twice.
func (c *relayClient) run(ctx context.Context, cmd relayCommand) {
	c.mu.Lock()
	for id, r := range c.results {
		if time.Since(r.at) > relayClientRemember {
			delete(c.results, id)
		}
	}
	r, seen := c.results[cmd.ID]
	c.mu.Unlock()
	if !seen {
		r = relayResult{at: time.Now()}
		switch cmd.Type {
		case "start":
			switch {
			case cmd.Start == nil:
				r.err = "empty start command"
			case c.m.paused():
				r.err = uiPausedMsg
			default:
				id, _, _, err := c.m.webhookStart(*cmd.Start)
				if err != nil {
					r.err = err.Error()
				}
				r.taskID = id
			}
		case "message":
			if _, err := c.m.webhookMessage(cmd.TaskID, cmd.Text); err != nil {
				r.err = err.Error()
			}
		case "stop":
			if err := c.m.webhookStop(cmd.TaskID); err != nil {
				r.err = err.Error()
			}
		case "permission":
			if cmd.Perm == nil {
				r.err = "empty permission command"
			} else if err := c.m.webhookPermission(cmd.TaskID, cmd.Perm.ID, cmd.Perm.Decision, cmd.Perm.Hash); err != nil {
				r.err = err.Error()
			}
		default:
			r.err = "unknown command " + cmd.Type
		}
		c.mu.Lock()
		c.results[cmd.ID] = r
		c.mu.Unlock()
		if r.err != "" {
			c.logf("relay: %s command %s failed: %s", cmd.Type, cmd.ID, r.err)
		}
	}
	body := map[string]string{"taskId": r.taskID, "error": r.err}
	if res, err := c.call(ctx, http.MethodPost, "/relay/commands/"+cmd.ID+"/done?host="+c.name, body, 15*time.Second); err == nil {
		res.Body.Close()
	}
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

// snapshot is the task list and the latest events of the newest tasks.
func (c *relayClient) snapshot() ([]byte, error) {
	tasks := c.m.webhookList()
	if len(tasks) > relayMaxTasks {
		tasks = tasks[:relayMaxTasks]
	}
	details := map[string]map[string]any{}
	for i, t := range tasks {
		if i >= relayPushDetails {
			break
		}
		id, _ := t["id"].(string)
		if d, err := c.m.webhookDetail(id); err == nil {
			details[id] = d
		}
	}
	return json.Marshal(map[string]any{"tasks": tasks, "details": details})
}

func (c *relayClient) pushLoop(ctx context.Context) {
	var last []byte
	var lastAt time.Time
	tick := time.NewTicker(relayPushEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-c.kick:
		}
		b, err := c.snapshot()
		if err != nil || (bytes.Equal(b, last) && time.Since(lastAt) < relayPushHeartbeat) {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.base+"/relay/state?host="+c.name, bytes.NewReader(b))
		if err != nil {
			continue
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Content-Type", "application/json")
		pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		res, err := c.hc.Do(req.WithContext(pctx))
		cancel()
		if err != nil {
			c.setOnline(false, "cannot reach the relay: "+err.Error())
			continue
		}
		res.Body.Close()
		if res.StatusCode == http.StatusNoContent {
			last, lastAt = b, time.Now()
		}
	}
}
