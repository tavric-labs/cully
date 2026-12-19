package cully

import (
	"encoding/json"
	"sync"
	"testing"
)

// memState is a store with no database: it stands in for a remote store to prove callers use uiState only.
type memState struct {
	mu   sync.Mutex
	docs map[string]map[string]string
	logs map[string][]string
	meta map[string]string
	puts int
}

func newMemState() *memState {
	return &memState{docs: map[string]map[string]string{}, logs: map[string][]string{}, meta: map[string]string{}}
}
func (m *memState) ok() bool                 { return true }
func (m *memState) put(ns, id string, v any) { _ = m.putStrict(ns, id, v) }
func (m *memState) putStrict(ns, id string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.docs[ns] == nil {
		m.docs[ns] = map[string]string{}
	}
	m.docs[ns][id] = string(b)
	m.puts++
	return nil
}
func (m *memState) get(ns, id string, v any) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.docs[ns][id]
	return ok && json.Unmarshal([]byte(b), v) == nil
}
func (m *memState) del(ns, id string) { m.mu.Lock(); delete(m.docs[ns], id); m.mu.Unlock() }
func (m *memState) all(ns string) []json.RawMessage {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []json.RawMessage
	for _, b := range m.docs[ns] {
		out = append(out, json.RawMessage(b))
	}
	return out
}
func (m *memState) logAdd(ns string, v any, _ int) {
	b, _ := json.Marshal(v)
	m.mu.Lock()
	m.logs[ns] = append(m.logs[ns], string(b))
	m.mu.Unlock()
}
func (m *memState) logDel(ns string) { m.mu.Lock(); delete(m.logs, ns); m.mu.Unlock() }
func (m *memState) logAll(ns string) []json.RawMessage {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []json.RawMessage
	for _, b := range m.logs[ns] {
		out = append(out, json.RawMessage(b))
	}
	return out
}
func (m *memState) metaGet(k string) string { m.mu.Lock(); defer m.mu.Unlock(); return m.meta[k] }
func (m *memState) metaSet(k, v string)     { m.mu.Lock(); m.meta[k] = v; m.mu.Unlock() }
func (m *memState) count(ns string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.docs[ns]), nil
}
func (m *memState) hasRecall() bool                   { return false }
func (m *memState) recallReplace([][2]string) error   { return nil }
func (m *memState) recallSearch(string, int) []string { return nil }

func TestUICallersUseTheStateInterfaceOnly(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Cleanup(uiCloseStores)
	mem := newMemState()
	setUIState(mem)
	t.Cleanup(func() { setUIState(nil) })

	if err := saveDefaultHarness(defaultHarnessConfig{}); err != nil {
		t.Fatal(err)
	}
	if mem.puts == 0 {
		t.Fatal("saveDefaultHarness bypassed the state interface")
	}
	uiDB().put("task", "t1", map[string]string{"id": "t1"})
	counts := setupCounts()
	found := false
	for _, c := range counts {
		if c.Label == "Tasks" && c.N == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("setupCounts did not read through the interface: %+v", counts)
	}
	if got := (&uiManager{}).localRecall("anything about sessions"); got != "" {
		t.Fatalf("localRecall with no recall index = %q", got)
	}
	// The local database was never opened for any of this.
	uiStoresMu.Lock()
	n := len(uiStores)
	uiStoresMu.Unlock()
	if n != 0 {
		t.Fatalf("the local database was opened %d time(s) despite an override", n)
	}
}
