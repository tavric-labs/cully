package cully

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mcp-runtime/cully/internal/memory"
)

type uiCall func(context.Context, string, any, any) error
type remoteUIState struct {
	account string
	call    uiCall
	seal    cipher.AEAD
	local   *uiStore
}

var _ uiState = (*remoteUIState)(nil)

func newRemoteUIState(call uiCall, key []byte, local *uiStore) (*remoteUIState, error) {
	if len(key) != 32 {
		return nil, errors.New("UI state requires a 32-byte key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	seal, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &remoteUIState{call: call, seal: seal, local: local}, nil
}

type uiPrivateRow struct {
	Kind, NS, ID string
	Body         json.RawMessage
}

func uiRowKey(s string) string        { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func (r uiPrivateRow) bucket() string { return uiRowKey(r.Kind + "\x00" + r.NS) }
func (r uiPrivateRow) item() string   { return uiRowKey(r.ID) }
func (s *remoteUIState) request(in memory.UIInput) (memory.UIResult, error) {
	name := "cully_ui_read"
	if in.Write() {
		name = "cully_ui_write"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var out memory.UIResult
	err := s.call(ctx, name, in, &out)
	if err != nil {
		log.Print("hosted UI state: ", in.Action, " failed")
	}
	return out, err
}
func (s *remoteUIState) save(action string, r uiPrivateRow, keep int) error {
	_, err := s.writeRow(action, r, keep, 0)
	return err
}
func (s *remoteUIState) writeRow(action string, r uiPrivateRow, keep int, expected int64) (bool, error) {
	data, err := json.Marshal(r)
	if err != nil {
		return false, err
	}
	in := memory.UIInput{Action: action, Bucket: r.bucket(), Item: r.item(), Keep: keep, Expected: expected}
	// Authenticate the addressing too. An MCP writer cannot forge a task or transplant settings.
	in.Payload = base64.StdEncoding.EncodeToString(s.seal.Seal(nil, nil, data, []byte(in.Bucket+in.Item)))
	if err = in.Validate(); err != nil {
		return false, errors.New("UI row exceeds the hosted size limit")
	}
	out, err := s.request(in)
	return out.Count == 1, err
}

func (s *remoteUIState) decodeRow(v memory.UIRow) (uiPrivateRow, error) {
	var r uiPrivateRow
	data, err := base64.StdEncoding.DecodeString(v.Payload)
	if err != nil {
		return r, err
	}
	b, err := s.seal.Open(nil, nil, data, []byte(v.Bucket+v.Item))
	if err != nil || json.Unmarshal(b, &r) != nil || r.bucket() != v.Bucket || r.item() != v.Item {
		return r, errors.New("cannot authenticate hosted UI state; check the key")
	}
	return r, nil
}
func (s *remoteUIState) read(in memory.UIInput) ([]uiPrivateRow, error) {
	var rows []uiPrivateRow
	for {
		out, err := s.request(in)
		if err != nil {
			return nil, err
		}
		for _, v := range out.Rows {
			if v.Seq <= in.After || in.Action != "scan" && in.Bucket != v.Bucket || in.Action == "get" && in.Item != v.Item {
				return nil, errors.New("unexpected hosted UI row")
			}
			r, err := s.decodeRow(v)
			if err != nil {
				return nil, err
			}
			rows = append(rows, r)
			in.After = v.Seq
		}
		if !out.More {
			return rows, nil
		}
		if len(out.Rows) == 0 {
			return nil, errors.New("empty hosted UI page")
		}
	}
}
func (s *remoteUIState) ok() bool { return s != nil && s.call != nil }
func (s *remoteUIState) putStrict(ns, id string, v any) error {
	if ns == "settings" || ns == "bootstrap" {
		return s.local.putStrict(ns, id, v)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.save("put", uiPrivateRow{"doc", ns, id, b}, 0)
}
func (s *remoteUIState) put(ns, id string, v any) { s.local.warn("hosted put", s.putStrict(ns, id, v)) }
func (s *remoteUIState) load(kind, ns, id string, v any) bool {
	r := uiPrivateRow{Kind: kind, NS: ns, ID: id}
	rows, err := s.read(memory.UIInput{Action: "get", Bucket: r.bucket(), Item: r.item()})
	s.local.warn("hosted get", err)
	return err == nil && len(rows) == 1 && json.Unmarshal(rows[0].Body, v) == nil
}
func (s *remoteUIState) get(ns, id string, v any) bool {
	if ns == "settings" || ns == "bootstrap" {
		return s.local.get(ns, id, v)
	}
	return s.load("doc", ns, id, v)
}
func (s *remoteUIState) del(ns, id string) {
	if ns == "settings" || ns == "bootstrap" {
		s.local.del(ns, id)
		return
	}
	r := uiPrivateRow{Kind: "doc", NS: ns, ID: id}
	_, _ = s.request(memory.UIInput{Action: "delete", Bucket: r.bucket(), Item: r.item()})
}
func (s *remoteUIState) list(kind, ns string) []json.RawMessage {
	rows, err := s.read(memory.UIInput{Action: "list", Bucket: uiPrivateRow{Kind: kind, NS: ns}.bucket()})
	s.local.warn("hosted list", err)
	var out []json.RawMessage
	for _, r := range rows {
		out = append(out, r.Body)
	}
	return out
}
func (s *remoteUIState) all(ns string) []json.RawMessage {
	if ns == "settings" || ns == "bootstrap" {
		return s.local.all(ns)
	}
	return s.list("doc", ns)
}
func (s *remoteUIState) count(ns string) (int, error) {
	if ns == "settings" || ns == "bootstrap" {
		return s.local.count(ns)
	}
	v, err := s.request(memory.UIInput{Action: "count", Bucket: uiPrivateRow{Kind: "doc", NS: ns}.bucket()})
	return v.Count, err
}
func (s *remoteUIState) logAll(ns string) []json.RawMessage { return s.list("log", ns) }
func (s *remoteUIState) logAdd(ns string, v any, keep int) {
	b, err := json.Marshal(v)
	if err == nil {
		err = s.save("append", uiPrivateRow{"log", ns, uuid.NewString(), b}, keep)
	}
	s.local.warn("hosted append", err)
}
func (s *remoteUIState) logDel(ns string) {
	_, _ = s.request(memory.UIInput{Action: "clear", Bucket: uiPrivateRow{Kind: "log", NS: ns}.bucket()})
}
func machineMeta(k string) bool {
	switch k {
	case "schema_version", "imported", "machine_id", "machine_name", "paused", "paused_at", "sync_consent", "last_push", "last_pull", "pull_cursor", "pull_since":
		return true
	}
	return strings.HasPrefix(k, "setup.")
}
func (s *remoteUIState) metaGet(k string) string {
	if machineMeta(k) {
		return s.local.metaGet(k)
	}
	var v string
	s.load("meta", "", k, &v)
	return v
}
func (s *remoteUIState) metaSet(k, v string) {
	if machineMeta(k) {
		s.local.metaSet(k, v)
		return
	}
	b, _ := json.Marshal(v)
	s.local.warn("hosted meta", s.save("put", uiPrivateRow{"meta", "", k, b}, 0))
}

// Hosted recall uses MCP. Keep the local SQLite full-text index out of hosted state.
func (s *remoteUIState) hasRecall() bool                   { return false }
func (s *remoteUIState) recallReplace([][2]string) error   { return nil }
func (s *remoteUIState) recallSearch(string, int) []string { return nil }
