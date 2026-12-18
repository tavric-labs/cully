package cully

import (
	"context"
	"errors"
	"github.com/mcp-runtime/cully/internal/memory"
	"io"
	"testing"
)

func TestLocalUploadCheckpoint(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Cleanup(uiCloseStores)
	if err := runLocalSyncCLI(io.Discard, nil); err == nil {
		t.Fatal("local mode uploaded state")
	}
	local := uiLocalDB()
	s, err := newRemoteUIState(nil, make([]byte, 32), local)
	if err != nil {
		t.Fatal(err)
	}
	u := localUpload{m: newUIManager(uiConfig{}), scope: "one", remote: s, result: &uiSyncResult{}}
	count := 0
	write := func(_ string) (bool, error) { count++; return true, nil }
	if err = u.send("a", "data", write); err != nil {
		t.Fatal(err)
	}
	if err = u.send("b", "more", func(string) (bool, error) { return false, errors.New("disconnected") }); err == nil {
		t.Fatal("lost error")
	}
	uiCloseStores()
	s.local = uiLocalDB()
	for _, item := range [][2]string{{"a", "data"}, {"b", "more"}, {"a", "updated"}} {
		if err = u.send(item[0], item[1], write); err != nil {
			t.Fatal(err)
		}
	}
	if count != 3 || u.skipped != 1 {
		t.Fatal(count, u.skipped)
	}
	u.scope = "two"
	if err = u.send("a", "updated", write); err != nil || count != 4 {
		t.Fatal("checkpoint leaked across destinations")
	}
	if err = u.send("secret", "password=synthetic-value", write); err != nil || count != 4 || u.result.Withheld != 1 {
		t.Fatal("outbound check failed")
	}
}
func TestSyncRowRejectsConcurrentEdit(t *testing.T) {
	var row memory.UIRow
	call := func(ctx context.Context, name string, arg, dest any) error {
		in := arg.(memory.UIInput)
		out := dest.(*memory.UIResult)
		if name == "cully_ui_read" {
			if row.Seq != 0 {
				out.Rows = []memory.UIRow{row}
			}
			return nil
		}
		if in.Action == "replace" && in.Expected != row.Seq {
			t.Fatal("missing version guard")
		}
		row = memory.UIRow{Bucket: in.Bucket, Item: in.Item, Payload: in.Payload, Seq: row.Seq + 1}
		out.Count = 1
		return nil
	}
	s, _ := newRemoteUIState(call, make([]byte, 32), nil)
	r := uiPrivateRow{"doc", "task", "one", []byte(`"first"`)}
	if ok, e := s.syncRow(r, ""); e != nil || !ok {
		t.Fatal(ok, e)
	}
	r.Body = []byte(`"different"`)
	if ok, e := s.syncRow(r, ""); e != nil || ok || row.Seq != 1 {
		t.Fatal("overwrote another machine", e)
	}
}
