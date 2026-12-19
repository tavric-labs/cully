package cully

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/transport/mcp"
)

// Consent is local and bound to one URL. Changing agents or passing --mcp-url
// never grants permission to send prompts or transcript excerpts.
type statePlan struct {
	Account string
	URL     string
	Copy    string
}

func savedPlan() statePlan {
	var plan statePlan
	uiLocalDB().get("bootstrap", "state", &plan)
	return plan
}
func hostedState() *remoteUIState {
	uiStateMu.RLock()
	defer uiStateMu.RUnlock()
	s, _ := uiStateOverride.(*remoteUIState)
	return s
}
func openState(endpoint string) (*remoteUIState, func(), error) {
	if err := setupMCPURLOK(endpoint); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(cullyDir(), "ui-mcp.json")
	var cfg struct{ URL, Token, Key string }
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, nil, errors.New("hosted UI state requires a private ui-mcp.json file (mode 0600)")
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &cfg) != nil || cfg.URL != endpoint || strings.TrimSpace(cfg.Token) == "" {
		return nil, nil, errors.New("check the URL and OAuth token in ui-mcp.json")
	}
	key, err := base64.StdEncoding.DecodeString(cfg.Key)
	if err != nil || len(key) != 32 {
		return nil, nil, errors.New("ui-mcp.json needs a base64 encoded 32-byte key")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	call, closeFn, err := mcp.ConnectUI(ctx, endpoint, cfg.Token)
	if err != nil {
		return nil, nil, err
	}
	s, err := newRemoteUIState(call, key, uiLocalDB())
	if err == nil {
		var identity memory.UIResult
		identity, err = s.request(memory.UIInput{Action: "scan"})
		if err == nil && identity.Account == "" {
			err = errors.New("server did not identify the signed-in account")
		}
		if err == nil {
			s.account = identity.Account
			err = s.check()
		}
	}
	if err != nil {
		closeFn()
		return nil, nil, err
	}
	return s, closeFn, nil
}
func (s *remoteUIState) check() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var health memory.Health
	var stats memory.Stats
	if err := s.call(ctx, "cully_verify", struct{}{}, &health); err != nil {
		return err
	}
	if !health.OK || !health.Healthy() {
		return errors.New("hosted memory verification failed")
	}
	if err := s.call(ctx, "cully_stats", struct{}{}, &stats); err != nil {
		return err
	}
	if stats.Backend == "" {
		return errors.New("missing hosted memory statistics")
	}
	// Check the key before writing anything, even if no copy was requested.
	out, err := s.request(memory.UIInput{Action: "scan"})
	if err != nil {
		return err
	}
	if out.Account != s.account {
		return errors.New("the signed-in account changed")
	}
	if len(out.Rows) > 0 {
		r := out.Rows[0]
		_, err = s.read(memory.UIInput{Action: "get", Bucket: r.Bucket, Item: r.Item})
	}
	return err
}
func activateState(endpoint *string) (func(), error) {
	plan := savedPlan()
	if plan.URL == "" {
		return func() {}, nil
	}
	if *endpoint != "" && *endpoint != plan.URL {
		return nil, errors.New("the requested MCP URL differs from the approved UI state server")
	}
	if plan.Copy != uiCopyToLocal && (setupMode() != "mcp" || uiLocalDB().metaGet(metaSetupURL) != plan.URL) {
		return func() {}, nil
	}
	s, closeFn, err := openState(plan.URL)
	if err != nil {
		return nil, err
	}
	if plan.Account != s.account {
		closeFn()
		return nil, errors.New("the signed-in account changed; approve the new account in Setup before sending UI state")
	}
	if plan.Copy != "" {
		toLocal := plan.Copy == uiCopyToLocal
		if err = s.copyRows(plan.Copy); err == nil {
			err = s.check()
		}
		if err != nil {
			closeFn()
			return nil, err
		}
		plan.Copy = ""
		if toLocal {
			plan.URL = ""
		}
		if err = s.local.putStrict("bootstrap", "state", plan); err != nil {
			closeFn()
			return nil, err
		}
		if toLocal {
			closeFn()
			return func() {}, nil
		}
	}
	*endpoint = plan.URL
	setUIState(s)
	return func() { setUIState(nil); closeFn() }, nil
}

// Copy at startup before any worker starts. Preserve existing destination keys.
// A stable identifier for each imported log makes interrupted copies retryable.
func (s *remoteUIState) copyRows(direction string) error {
	if direction == uiCopyToMCP {
		rows, err := s.local.snapshotRows()
		if err != nil {
			return err
		}
		for _, r := range rows {
			if err = s.save("insert", r, 0); err != nil {
				return err
			}
		}
		return nil
	}
	if direction != uiCopyToLocal {
		return errors.New("invalid state copy direction")
	}
	rows, err := s.read(memory.UIInput{Action: "scan"})
	if err != nil {
		return err
	}
	return s.local.importRows(rows)
}
func (s *uiStore) snapshotRows() ([]uiPrivateRow, error) {
	rows, err := s.db.Query(`SELECT 'doc',ns,id,body,updated FROM docs WHERE ns NOT IN ('bootstrap','settings')
 UNION ALL SELECT 'log',ns,cast(seq as text),body,at FROM log
 UNION ALL SELECT 'meta','',k,json_quote(v),0 FROM meta ORDER BY 5`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uiPrivateRow
	for rows.Next() {
		var r uiPrivateRow
		var stamp int64
		var body string
		if err = rows.Scan(&r.Kind, &r.NS, &r.ID, &body, &stamp); err != nil {
			return nil, err
		}
		r.Body = json.RawMessage(body)
		if r.Kind == "meta" && machineMeta(r.ID) {
			continue
		}
		if r.Kind == "log" {
			r.ID = uiRowKey(r.ID + ":" + body)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func (s *uiStore) importRows(rows []uiPrivateRow) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range rows {
		switch r.Kind {
		case "doc":
			if r.NS == "bootstrap" || r.NS == "settings" {
				continue
			}
			_, err = tx.Exec("INSERT OR IGNORE INTO docs(ns,id,body,updated) VALUES(?,?,?,?)", r.NS, r.ID, string(r.Body), time.Now().UnixNano())
		case "meta":
			if machineMeta(r.ID) {
				continue
			}
			var v string
			if err = json.Unmarshal(r.Body, &v); err != nil {
				return err
			}
			_, err = tx.Exec("INSERT OR IGNORE INTO meta(k,v) VALUES(?,?)", r.ID, v)
		case "log":
			_, err = tx.Exec("INSERT INTO log(ns,body,at) SELECT ?,?,? WHERE NOT EXISTS(SELECT 1 FROM log WHERE ns=? AND body=?)", r.NS, string(r.Body), time.Now().UnixNano(), r.NS, string(r.Body))
		default:
			return errors.New("unknown UI row")
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
