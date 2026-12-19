package cully

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
)

// The Memory page's backend: review, edit, pin and delete what Cully remembers. Every handler goes through the
// memory service with the person's owner (uiMemoryOwner), the same owner scoping the MCP tools use, so the page
// can only ever see and change that owner's records.
//
// Local mode uses the embedded service. A configured hosted UI calls MCP directly.
// Without a UI credential, the hosted Memory page cannot act as the owner.
// In that case, show a configuration notice.

const uiMemoryPage = 50

// uiHostedMCPURL is the --mcp-url this server was started with, for the Memory page to name.
var uiHostedMCPURL atomic.Pointer[string]

// uiMemoryNotice is what the page says when it cannot read the data.
const uiMemoryHostedNotice = "This computer is set to MCP mode: your memory is on the shared Cully server, not in a file here. " +
	"To review hosted records here, configure ui-mcp.json and enable private hosted UI state in Setup. " +
	"The capture settings below still apply."

// memoryService returns the browsable embedded service, or writes the plain answer and returns false.
func memoryService(w http.ResponseWriter) (memory.Service, bool) {
	if state := hostedState(); state != nil {
		return memory.Service{Store: hostedMemory{state.call}}, true
	}
	svc := embeddedService()
	if svc == nil {
		uiError(w, http.StatusNotImplemented, uiMemoryHostedNotice)
		return memory.Service{}, false
	}
	if !svc.Browsable() {
		uiError(w, http.StatusNotImplemented, "this memory store cannot be browsed from here")
		return memory.Service{}, false
	}
	return *svc, true
}

// uiPublicURL keeps only scheme, host and path of a server URL, so a token in the user info or query string is
// never echoed to the page.
func uiPublicURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}

func memoryFail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, memory.ErrInvalid):
		uiError(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), memory.ErrInvalid.Error()+": "))
	case errors.Is(err, memory.ErrConflict):
		uiError(w, http.StatusConflict, err.Error())
	default:
		uiError(w, http.StatusBadGateway, "memory could not do that: "+uiClipWords(err.Error(), 160))
	}
}

// memoryInfoGet says which mode and which file the data is in, what this page can do there, and the capture setting.
func (s *uiServer) memoryInfoGet(w http.ResponseWriter, r *http.Request) {
	info := map[string]any{"capture": uiCaptureState()}
	if svc := embeddedService(); svc != nil {
		info["mode"], info["browsable"] = "local", svc.Browsable()
		info["file"] = MemoryDBPath()
		if fi, err := os.Stat(MemoryDBPath()); err == nil {
			info["bytes"] = fi.Size()
		}
		info["configFile"] = uiStorePath()
		info["capabilities"] = svc.Capabilities()
		info["schema"] = map[string]any{"kinds": memory.Kinds, "statuses": memory.Statuses, "sources": memory.Sources}
	} else {
		info["mode"], info["browsable"] = "mcp", false
		server := uiDB().metaGet(metaSetupURL)
		if u := uiHostedMCPURL.Load(); u != nil && *u != "" {
			server = *u
		}
		info["server"] = uiPublicURL(server)
		info["configFile"] = uiStorePath()
		if hostedState() != nil {
			info["browsable"] = true
			info["schema"] = map[string]any{"kinds": memory.Kinds, "statuses": memory.Statuses, "sources": memory.Sources}
		} else {
			info["notice"] = uiMemoryHostedNotice
		}
	}
	uiJSON(w, http.StatusOK, info)
}

func (s *uiServer) memoryRecords(w http.ResponseWriter, r *http.Request) {
	svc, ok := memoryService(w)
	if !ok {
		return
	}
	q := r.URL.Query()
	b := memory.BrowseQuery{Kind: q.Get("kind"), Area: q.Get("area"), Project: q.Get("project"), Status: q.Get("status"), Source: q.Get("source"), Query: q.Get("q"), SessionRef: q.Get("session_ref")}
	b.Limit, _ = strconv.Atoi(q.Get("limit"))
	if b.Limit <= 0 || b.Limit > 200 {
		b.Limit = uiMemoryPage
	}
	b.Offset, _ = strconv.Atoi(q.Get("offset"))
	switch q.Get("pinned") {
	case "yes":
		t := true
		b.Pinned = &t
	case "no":
		f := false
		b.Pinned = &f
	}
	res, err := svc.Browse(r.Context(), uiMemoryOwner(), b)
	if err != nil {
		memoryFail(w, err)
		return
	}
	uiJSON(w, http.StatusOK, res)
}

// memoryRecord returns one record with its revision history.
func (s *uiServer) memoryRecord(w http.ResponseWriter, r *http.Request) {
	svc, ok := memoryService(w)
	if !ok {
		return
	}
	id := r.PathValue("id")
	res, err := svc.Execute(r.Context(), uiMemoryOwner(), memory.Request{Operation: "get", ID: &memory.IDInput{EntryID: id}})
	if err != nil {
		memoryFail(w, err)
		return
	}
	if res.Entry == nil {
		uiError(w, http.StatusNotFound, "no such record")
		return
	}
	revs, err := svc.Revisions(r.Context(), uiMemoryOwner(), id)
	if err != nil {
		memoryFail(w, err)
		return
	}
	uiJSON(w, http.StatusOK, map[string]any{"entry": res.Entry, "revisions": revs})
}

type uiMemoryEdit struct {
	Summary   *string `json:"summary"`
	Approach  *string `json:"approach"`
	Outcome   *string `json:"outcome"`
	Issue     *string `json:"issue"`
	Learning  *string `json:"learning"`
	NextSteps *string `json:"next_steps"`
}

// memoryEdit saves a hand edit. The service marks the record user-edited and writes a revision, so capture
// never overwrites it again.
func (s *uiServer) memoryEdit(w http.ResponseWriter, r *http.Request) {
	svc, ok := memoryService(w)
	if !ok {
		return
	}
	var body uiMemoryEdit
	if !uiDecode(w, r, &body) {
		return
	}
	res, err := svc.Execute(r.Context(), uiMemoryOwner(), memory.Request{Operation: "update", Update: &memory.UpdateInput{
		EntryID: r.PathValue("id"), Summary: body.Summary, Approach: body.Approach, Outcome: body.Outcome, Issue: body.Issue, Learning: body.Learning, NextSteps: body.NextSteps}})
	if err != nil {
		memoryFail(w, err)
		return
	}
	if res.Entry == nil {
		uiError(w, http.StatusNotFound, "no such record")
		return
	}
	uiJSON(w, http.StatusOK, res.Entry)
}

func (s *uiServer) memoryPin(w http.ResponseWriter, r *http.Request) {
	svc, ok := memoryService(w)
	if !ok {
		return
	}
	var body struct {
		Pinned bool `json:"pinned"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	e, err := svc.SetLocked(r.Context(), uiMemoryOwner(), r.PathValue("id"), body.Pinned)
	if err != nil {
		memoryFail(w, err)
		return
	}
	if e == nil {
		uiError(w, http.StatusNotFound, "no such record")
		return
	}
	uiJSON(w, http.StatusOK, e)
}

func (s *uiServer) memoryDelete(w http.ResponseWriter, r *http.Request) {
	svc, ok := memoryService(w)
	if !ok {
		return
	}
	res, err := svc.Execute(r.Context(), uiMemoryOwner(), memory.Request{Operation: "delete", ID: &memory.IDInput{EntryID: r.PathValue("id")}})
	if err != nil {
		memoryFail(w, err)
		return
	}
	if !res.Deleted {
		uiError(w, http.StatusNotFound, "no such record")
		return
	}
	uiJSON(w, http.StatusOK, map[string]any{"deleted": 1})
}

// memoryForget deletes every record of one session or folder (project label).
func (s *uiServer) memoryForget(w http.ResponseWriter, r *http.Request) {
	svc, ok := memoryService(w)
	if !ok {
		return
	}
	var body memory.ForgetInput
	if !uiDecode(w, r, &body) {
		return
	}
	n, err := svc.Forget(r.Context(), uiMemoryOwner(), body)
	if err != nil {
		memoryFail(w, err)
		return
	}
	uiJSON(w, http.StatusOK, map[string]any{"deleted": n})
}

// memoryExport downloads every record, with its history, as one JSON file.
func (s *uiServer) memoryExport(w http.ResponseWriter, r *http.Request) {
	svc, ok := memoryService(w)
	if !ok {
		return
	}
	type item struct {
		memory.Entry
		Revisions []memory.Revision `json:"revisions"`
	}
	out := struct {
		ExportedAt time.Time `json:"exported_at"`
		File       string    `json:"file"`
		Records    []item    `json:"records"`
	}{ExportedAt: time.Now().UTC(), File: MemoryDBPath(), Records: []item{}}
	if hostedState() != nil {
		out.File = "hosted"
	}
	owner := uiMemoryOwner()
	for off := 0; ; off += 200 {
		page, err := svc.Browse(r.Context(), owner, memory.BrowseQuery{Limit: 200, Offset: off})
		if err != nil {
			memoryFail(w, err)
			return
		}
		for _, e := range page.Entries {
			revs, err := svc.Revisions(r.Context(), owner, e.ID)
			if err != nil {
				memoryFail(w, err)
				return
			}
			out.Records = append(out.Records, item{e, revs})
		}
		if len(page.Entries) < 200 {
			break
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="cully-memory-`+time.Now().Format("20060102")+`.json"`)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(out)
}
