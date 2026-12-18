package cully

import (
	"context"
	"encoding/json"
	"github.com/mcp-runtime/cully/internal/memory"
	"strings"
	"testing"
)

func TestPrivateStateCopyAndAuthentication(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Cleanup(uiCloseStores)
	local := uiLocalDB()
	local.put("task", "one", "private prompt")
	local.put("settings", "policy", "local")
	local.metaSet("setup.mode", "local")
	local.metaSet("example", "value")
	local.logAdd("events", "example", 3)
	var saved []memory.UIRow
	call := func(ctx context.Context, name string, arg, dest any) error {
		in := arg.(memory.UIInput)
		out := dest.(*memory.UIResult)
		if in.Write() {
			if name != "cully_ui_write" || strings.Contains(in.Payload, "private prompt") {
				t.Fatal("unsafe write")
			}
			saved = append(saved, memory.UIRow{Bucket: in.Bucket, Item: in.Item, Payload: in.Payload, Seq: int64(len(saved) + 1)})
		} else {
			for _, r := range saved {
				if r.Seq > in.After && (in.Action == "scan" || in.Bucket == r.Bucket && (in.Action != "get" || in.Item == r.Item)) {
					if len(out.Rows) == 1 {
						out.More = true
						break
					}
					out.Rows = append(out.Rows, r)
				}
			}
		}
		return nil
	}
	s, err := newRemoteUIState(call, make([]byte, 32), local)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.copyRows(uiCopyToMCP); err != nil {
		t.Fatal(err)
	}
	if len(saved) != 3 {
		t.Fatal("copied settings or missed records", len(saved))
	}
	var v string
	if !s.get("task", "one", &v) || v != "private prompt" || s.metaGet("example") != "value" || len(s.logAll("events")) != 1 {
		t.Fatal("missing remote data")
	}
	local.put("task", "one", "new")
	local.logDel("events")
	for range 2 {
		if err = s.copyRows(uiCopyToLocal); err != nil {
			t.Fatal(err)
		}
	}
	if !local.get("task", "one", &v) || v != "new" || len(local.logAll("events")) != 1 {
		t.Fatal("overwrote a change or duplicated a log")
	}
	saved[0].Payload = saved[1].Payload
	if err = s.copyRows(uiCopyToLocal); err == nil {
		t.Fatal("accepted tampered row")
	}
}
func TestHostedStateRequiresConsent(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Cleanup(uiCloseStores)
	endpoint := "https://example.invalid/mcp"
	newSetupEngine(nil).RecordMode("mcp", endpoint)
	closeFn, err := activateState(&endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer closeFn()
	if hostedState() != nil {
		t.Fatal("agent setup granted permission to send UI data")
	}
	uiLocalDB().put("bootstrap", "state", statePlan{URL: endpoint})
	other := "https://other.invalid/mcp"
	if _, err := activateState(&other); err == nil {
		t.Fatal("accepted a different URL")
	}
	if _, err := activateState(&endpoint); err == nil {
		t.Fatal("missing credential allowed")
	}
}
func TestHostedMemoryPaging(t *testing.T) {
	h := hostedMemory{func(ctx context.Context, name string, in, out any) error {
		q := in.(memory.BrowseQuery)
		if name != "cully_browse" || q.Limit > 50 || q.Pinned == nil {
			t.Fatal("lost query")
		}
		return json.Unmarshal([]byte(`{"total":2,"entries":[{"summary":"note"}]}`), out)
	}}
	yes := true
	page, err := h.Browse(context.Background(), "ignored", memory.BrowseQuery{Limit: 200, Pinned: &yes})
	if err != nil || len(page.Entries) != 2 {
		t.Fatal(page, err)
	}
}
