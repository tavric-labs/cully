package cully

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type uiFakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *uiFakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *uiFakeClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func TestSWRServesStaleAndRefreshesInTheBackground(t *testing.T) {
	clk := &uiFakeClock{t: time.Unix(1000, 0)}
	c := &uiSWR{TTL: 5 * time.Second, MinRefresh: time.Second, Now: clk.now}
	var n atomic.Int32
	release := make(chan struct{})
	build := func() ([]byte, error) {
		v := n.Add(1)
		if v > 1 {
			<-release
		}
		return []byte(fmt.Sprintf(`{"v":%d}`, v)), nil
	}
	get := func() string {
		b, err := c.Get(build)
		if err != nil {
			t.Fatal(err)
		}
		return string(b.JSON)
	}
	if got := get(); got != `{"v":1}` { // nothing kept: the first request builds
		t.Fatalf("first = %s", got)
	}
	clk.add(4 * time.Second)
	if got := get(); got != `{"v":1}` || n.Load() != 1 {
		t.Fatalf("fresh body rebuilt: %s builds=%d", got, n.Load())
	}
	clk.add(2 * time.Second) // past the TTL
	for i := 0; i < 5; i++ { // a refresh runs (and blocks); every request still gets the kept body at once
		if got := get(); got != `{"v":1}` {
			t.Fatalf("stale request = %s", got)
		}
	}
	close(release)
	c.Wait()
	if n.Load() != 2 || c.Builds() != 2 { // single flight: five stale requests started one build
		t.Fatalf("builds = %d / %d, want 2", n.Load(), c.Builds())
	}
	if got := get(); got != `{"v":2}` {
		t.Fatalf("after refresh = %s", got)
	}
}

func TestSWRSoftAndHardInvalidation(t *testing.T) {
	clk := &uiFakeClock{t: time.Unix(1000, 0)}
	c := &uiSWR{TTL: time.Hour, MinRefresh: 2 * time.Second, Now: clk.now}
	var n atomic.Int32
	build := func() ([]byte, error) { return []byte(fmt.Sprintf(`%d`, n.Add(1))), nil }
	get := func() string { b, _ := c.Get(build); return string(b.JSON) }
	if get() != "1" {
		t.Fatal("first")
	}
	c.Stale() // a change in the background: still served, but not refreshed before MinRefresh
	if get() != "1" {
		t.Fatal("soft stale should serve the kept body")
	}
	c.Wait()
	if n.Load() != 1 {
		t.Fatalf("refreshed too early: %d", n.Load())
	}
	clk.add(3 * time.Second)
	if get() != "1" { // served at once, refresh started
		t.Fatal("soft stale after MinRefresh should still serve the kept body")
	}
	c.Wait()
	if get() != "2" {
		t.Fatalf("not refreshed: %d", n.Load())
	}
	c.Invalidate() // a change you made: the next read waits for a new build
	if got := get(); got != "3" {
		t.Fatalf("after Invalidate = %s", got)
	}
}

func TestSWRBuildErrorKeepsTheOldBody(t *testing.T) {
	clk := &uiFakeClock{t: time.Unix(1000, 0)}
	c := &uiSWR{TTL: time.Second, Now: clk.now}
	fail := false
	build := func() ([]byte, error) {
		if fail {
			return nil, fmt.Errorf("boom")
		}
		return []byte("ok"), nil
	}
	if b, err := c.Get(build); err != nil || string(b.JSON) != "ok" {
		t.Fatal(err)
	}
	fail = true
	clk.add(2 * time.Second)
	b, err := c.Get(build)
	c.Wait()
	if err != nil || string(b.JSON) != "ok" {
		t.Fatalf("stale on error: %v", err)
	}
	if b, err = c.Get(build); err != nil || string(b.JSON) != "ok" {
		t.Fatalf("kept body lost after failed refresh: %v", err)
	}
	c.Invalidate()
	if _, err = c.Get(build); err == nil {
		t.Fatal("a dropped body with a failing build should report the error")
	}
}

func TestSWRServeEncodesETagAnd304(t *testing.T) {
	c := &uiSWR{TTL: time.Hour}
	build := func() ([]byte, error) { return uiEncodeJSON(map[string]int{"a": 1}) }
	do := func(hdr map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/x", nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		uiServeSWR(rec, req, c, build)
		return rec
	}
	plain := do(nil)
	if plain.Code != 200 || plain.Body.String() != "{\"a\":1}\n" || plain.Header().Get("Cache-Control") != "no-cache, private" {
		t.Fatalf("plain = %d %q %v", plain.Code, plain.Body.String(), plain.Header())
	}
	zipped := do(map[string]string{"Accept-Encoding": "gzip"})
	zr, err := gzip.NewReader(zipped.Body)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(zr); string(b) != "{\"a\":1}\n" || zipped.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("gzip body = %q", b)
	}
	if plain.Header().Get("ETag") == zipped.Header().Get("ETag") || !strings.HasSuffix(zipped.Header().Get("ETag"), `-gzip"`) {
		t.Fatalf("etags: %q %q", plain.Header().Get("ETag"), zipped.Header().Get("ETag"))
	}
	if r := do(map[string]string{"If-None-Match": plain.Header().Get("ETag")}); r.Code != 304 || r.Body.Len() != 0 {
		t.Fatalf("conditional = %d body %d", r.Code, r.Body.Len())
	}
	if r := do(map[string]string{"If-None-Match": zipped.Header().Get("ETag"), "Accept-Encoding": "gzip"}); r.Code != 304 {
		t.Fatalf("conditional gzip = %d", r.Code)
	}
}

func TestConditionalJSONMiddleware(t *testing.T) {
	body := `{"hello":"world"}` + "\n"
	json := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			_, _ = io.WriteString(w, body)
		}
	}
	h := uiConditionalJSON(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json":
			json(200)(w, r)
		case "/err":
			json(400)(w, r)
		case "/text":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "plain")
		case "/own":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("ETag", `"mine"`)
			_, _ = io.WriteString(w, body)
		case "/sniff":
			_, _ = io.WriteString(w, "no content type")
		case "/empty":
			w.WriteHeader(204)
		}
	}))
	first := httptest.NewRecorder()
	h.ServeHTTP(first, httptest.NewRequest("GET", "/json", nil))
	etag := first.Header().Get("ETag")
	if first.Code != 200 || first.Body.String() != body || !strings.HasPrefix(etag, `"`) || strings.HasPrefix(etag, "W/") {
		t.Fatalf("first = %d %q etag %q", first.Code, first.Body.String(), etag)
	}
	if first.Header().Get("Cache-Control") != "" { // the layer leaves the policy to the server
		t.Fatalf("cache-control = %q", first.Header().Get("Cache-Control"))
	}
	tests := []struct {
		name, method, path, inm string
		code                    int
		bodyLen                 int
		wantTag                 bool
	}{
		{"match", "GET", "/json", etag, 304, 0, true},
		{"weak match", "GET", "/json", "W/" + etag, 304, 0, true},
		{"list match", "GET", "/json", `"zzz", ` + etag, 304, 0, true},
		{"star", "GET", "/json", "*", 304, 0, true},
		{"mismatch", "GET", "/json", `"other"`, 200, len(body), true},
		{"no header", "GET", "/json", "", 200, len(body), true},
		{"error status is not conditional", "GET", "/err", "*", 400, len(body), false},
		{"text untouched", "GET", "/text", "*", 200, 5, false},
		{"own etag kept", "GET", "/own", `"nope"`, 200, len(body), true},
		{"sniffed type untouched", "GET", "/sniff", "*", 200, 15, false},
		{"no content", "GET", "/empty", "*", 204, 0, false},
		{"POST never 304", "POST", "/json", "*", 200, len(body), false},
		{"PUT never 304", "PUT", "/json", "*", 200, len(body), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.inm != "" {
				req.Header.Set("If-None-Match", tc.inm)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.code || rec.Body.Len() != tc.bodyLen {
				t.Fatalf("%s %s: %d body %d, want %d body %d", tc.method, tc.path, rec.Code, rec.Body.Len(), tc.code, tc.bodyLen)
			}
			if got := rec.Header().Get("ETag") != ""; got != tc.wantTag {
				t.Fatalf("etag present = %v, want %v", got, tc.wantTag)
			}
		})
	}
	// A different body gets a different tag; gzip clients get a distinct (suffixed) tag.
	zr := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/json", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	h.ServeHTTP(zr, req)
	if !strings.HasSuffix(zr.Header().Get("ETag"), `-gzip"`) {
		t.Fatalf("gzip etag = %q", zr.Header().Get("ETag"))
	}
}

func TestConditionalJSONLeavesTheEventStreamFlowing(t *testing.T) {
	release := make(chan struct{})
	h := uiConditionalJSON(uiGzipJSON(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = io.WriteString(w, "id: 1\ndata: {}\n\n")
		w.(http.Flusher).Flush()
		<-release
	})))
	srv := httptest.NewServer(h)
	defer srv.Close()
	defer close(release)
	req, _ := http.NewRequest("GET", srv.URL, nil)
	req.Header.Set("If-None-Match", "*")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("ETag") != "" {
		t.Fatalf("stream = %d etag %q", res.StatusCode, res.Header.Get("ETag"))
	}
	buf := make([]byte, 64)
	done := make(chan string, 1)
	go func() { n, _ := res.Body.Read(buf); done <- string(buf[:n]) }()
	select {
	case got := <-done:
		if !strings.HasPrefix(got, "id: 1") {
			t.Fatalf("first chunk = %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the event stream was held back until the handler ended")
	}
}

func TestAPIJSONIsConditionalEndToEnd(t *testing.T) {
	srv, _, _ := uiTestServer(t, true)
	get := func(inm string, gz bool) *http.Response {
		return uiDo(t, "GET", srv.URL+"/api/pause", nil, func(r *http.Request) {
			uiAuthed(r)
			if inm != "" {
				r.Header.Set("If-None-Match", inm)
			}
			if gz {
				r.Header.Set("Accept-Encoding", "gzip")
			} else {
				r.Header.Set("Accept-Encoding", "identity") // the Go client would otherwise ask for gzip itself
			}
		})
	}
	r := get("", false)
	etag := r.Header.Get("ETag")
	if r.StatusCode != 200 || etag == "" || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("first = %d etag %q cc %q", r.StatusCode, etag, r.Header.Get("Cache-Control"))
	}
	if r = get(etag, false); r.StatusCode != 304 {
		t.Fatalf("conditional = %d", r.StatusCode)
	}
	if b, _ := io.ReadAll(r.Body); len(b) != 0 {
		t.Fatalf("304 carried %d bytes", len(b))
	}
	gz := get("", true)
	if gz.Header.Get("Content-Encoding") != "gzip" || gz.Header.Get("ETag") == etag {
		t.Fatalf("gzip = %q etag %q", gz.Header.Get("Content-Encoding"), gz.Header.Get("ETag"))
	}
	if r = get(gz.Header.Get("ETag"), true); r.StatusCode != 304 {
		t.Fatalf("conditional gzip = %d", r.StatusCode)
	}
	if r = uiDo(t, "POST", srv.URL+"/api/pause", map[string]any{"paused": false}, func(r *http.Request) { uiAuthed(r); r.Header.Set("If-None-Match", "*") }); r.StatusCode == 304 {
		t.Fatal("a POST was answered 304")
	}
}

func TestLibraryIsServedFromTheKeptSnapshot(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	srv, m, repo := uiTestServer(t, true)
	saved := uiListProcs
	uiListProcs = func() []uiProc { return nil }
	t.Cleanup(func() { uiListProcs = saved })
	uiWriteRichTranscript(t, filepath.Join(ConfigDir(), "projects", "enc"), uiTestSessA, repo)
	get := func(inm string) *http.Response {
		return uiDo(t, "GET", srv.URL+"/api/sessions/library", nil, func(r *http.Request) {
			uiAuthed(r)
			if inm != "" {
				r.Header.Set("If-None-Match", inm)
			}
		})
	}
	var lib uiLibrary
	first := get("")
	etag := first.Header.Get("ETag")
	uiReadJSON(t, first, &lib)
	if lib.Totals.Sessions != 1 || etag == "" {
		t.Fatalf("library = %+v etag %q", lib.Totals, etag)
	}
	builds := m.libCache.Builds()
	if r := get(etag); r.StatusCode != 304 || m.libCache.Builds() != builds {
		t.Fatalf("warm conditional = %d, builds %d -> %d", r.StatusCode, builds, m.libCache.Builds())
	}
	// A change you make (analysis off) is visible to the very next read, with no waiting for the TTL.
	if r := uiDo(t, "POST", srv.URL+"/api/sessions/analysis", map[string]any{"on": true}, uiAuthed); r.StatusCode != 200 {
		t.Fatalf("toggle = %d", r.StatusCode)
	}
	var after uiLibrary
	r := get(etag)
	if r.StatusCode != 200 {
		t.Fatalf("after toggle = %d, want a fresh body", r.StatusCode)
	}
	uiReadJSON(t, r, &after)
	if !after.Analysis.On {
		t.Fatal("the library read after the toggle still shows the old state")
	}
	// A new session file is picked up by the background refresh once the snapshot is older than MinRefresh.
	m.libCache.Stale()
	uiWriteRichTranscript(t, filepath.Join(ConfigDir(), "projects", "enc"), uiTestSessB, repo)
	deadline := time.Now().Add(10 * time.Second)
	for {
		var l uiLibrary
		uiReadJSON(t, get(""), &l)
		if l.Totals.Sessions == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the new session never reached the kept library: %+v", l.Totals)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func TestEventTailAndBeforePaging(t *testing.T) {
	srv, m, repo := uiTestServer(t, true)
	a := &uiAgent{id: "pg1", title: "t", repo: repo, tokens: m.cfg.Tokens, notify: make(chan struct{}), state: uiDone,
		uses: map[string]uiToolUse{}, files: map[string]struct{}{}, done: make(chan struct{}), created: time.Now()}
	close(a.done) // already finished: the cleanup must not wait on it
	for i := 1; i <= 10; i++ {
		a.addEvent(uiEvent{Kind: "text", Text: fmt.Sprintf("e%d", i)})
	}
	m.mu.Lock()
	m.agents[a.id] = a
	m.order = append(m.order, a.id)
	m.mu.Unlock()
	type page struct {
		uiAgentView
		EventList []uiEvent `json:"eventList"`
		Total     int       `json:"total"`
		First     int       `json:"first"`
		More      bool      `json:"more"`
	}
	tests := []struct {
		name, query string
		code        int
		seqs        []int
		total, from int
		more        bool
	}{
		{"latest 3", "?tail=3", 200, []int{8, 9, 10}, 10, 8, true},
		{"tail larger than the task", "?tail=50", 200, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, 10, 1, false},
		{"exactly all", "?tail=10", 200, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, 10, 1, false},
		{"before the first page", "?tail=3&before=8", 200, []int{5, 6, 7}, 10, 5, true},
		{"before reaches the start", "?tail=5&before=4", 200, []int{1, 2, 3}, 10, 1, false},
		{"before the first event", "?tail=5&before=1", 200, nil, 10, 0, false},
		{"before beyond the end", "?tail=2&before=99", 200, []int{9, 10}, 10, 9, true},
		{"before alone uses the default window", "?before=5", 200, []int{1, 2, 3, 4}, 10, 1, false},
		{"tail zero", "?tail=0", 400, nil, 0, 0, false},
		{"tail text", "?tail=abc", 400, nil, 0, 0, false},
		{"tail negative", "?tail=-4", 400, nil, 0, 0, false},
		{"before text", "?tail=2&before=x", 400, nil, 0, 0, false},
		{"before zero", "?tail=2&before=0", 400, nil, 0, 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := uiDo(t, "GET", srv.URL+"/api/agents/pg1"+tc.query, nil, uiAuthed)
			if res.StatusCode != tc.code {
				t.Fatalf("status %d, want %d", res.StatusCode, tc.code)
			}
			if tc.code != 200 {
				return
			}
			var p page
			uiReadJSON(t, res, &p)
			var got []int
			for _, e := range p.EventList {
				got = append(got, e.Seq)
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.seqs) || p.Total != tc.total || p.First != tc.from || p.More != tc.more || p.ID != "pg1" || p.Events != 10 {
				t.Fatalf("page = seqs %v total %d first %d more %v id %q events %d, want %v %d %d %v", got, p.Total, p.First, p.More, p.ID, p.Events, tc.seqs, tc.total, tc.from, tc.more)
			}
		})
	}
	// Without the options the answer is the old one: no event list at all.
	res := uiDo(t, "GET", srv.URL+"/api/agents/pg1", nil, uiAuthed)
	b, _ := io.ReadAll(res.Body)
	if strings.Contains(string(b), "eventList") || strings.Contains(string(b), `"total"`) {
		t.Fatalf("default answer changed: %s", b)
	}
	if res := uiDo(t, "GET", srv.URL+"/api/agents/nope?tail=3", nil, uiAuthed); res.StatusCode != 404 {
		t.Fatalf("unknown task = %d", res.StatusCode)
	}
	// The list never carries events, only the count.
	lres := uiDo(t, "GET", srv.URL+"/api/agents", nil, uiAuthed)
	lb, _ := io.ReadAll(lres.Body)
	if strings.Contains(string(lb), "eventList") || !strings.Contains(string(lb), `"events":10`) {
		t.Fatalf("list = %s", lb)
	}
}

func TestEventStreamTailStartsFromTheLatest(t *testing.T) {
	srv, m, repo := uiTestServer(t, true)
	a := &uiAgent{id: "pg2", title: "t", repo: repo, tokens: m.cfg.Tokens, notify: make(chan struct{}), state: uiDone,
		uses: map[string]uiToolUse{}, files: map[string]struct{}{}, done: make(chan struct{}), created: time.Now()}
	close(a.done) // already finished: the cleanup must not wait on it
	for i := 1; i <= 10; i++ {
		a.addEvent(uiEvent{Kind: "text", Text: fmt.Sprintf("e%d", i)})
	}
	m.mu.Lock()
	m.agents[a.id] = a
	m.mu.Unlock()
	read := func(q string, header map[string]string) string {
		req, _ := http.NewRequest("GET", srv.URL+"/api/agents/pg2/events"+q, nil)
		uiAuthed(req)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		res, err := http.DefaultClient.Do(req.WithContext(ctx))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	if got := read("?tail=3", nil); strings.Count(got, "data:") != 3 || !strings.Contains(got, "id: 8\n") || strings.Contains(got, "id: 7\n") {
		t.Fatalf("tail=3: %q", got)
	}
	if got := read("", nil); strings.Count(got, "data:") != 10 {
		t.Fatalf("default stream changed: %q", got)
	}
	if got := read("?tail=3", map[string]string{"Last-Event-ID": "9"}); strings.Count(got, "data:") != 1 {
		t.Fatalf("reconnect must resume after Last-Event-ID, got %q", got)
	}
}

func TestEventBoundsDropTheOldest(t *testing.T) {
	a := &uiAgent{tokens: &uiTokenPool{}, notify: make(chan struct{}), uses: map[string]uiToolUse{}, files: map[string]struct{}{}}
	for i := 1; i <= uiEventCap+25; i++ {
		a.addEvent(uiEvent{Kind: "text", Text: "x"})
	}
	if len(a.events) != uiEventCap || a.events[0].Seq != 26 || a.events[len(a.events)-1].Seq != uiEventCap+25 {
		t.Fatalf("count cap: len %d first %d", len(a.events), a.events[0].Seq)
	}
	// The byte cap: big events push the oldest out even under the count cap.
	b := &uiAgent{tokens: &uiTokenPool{}, notify: make(chan struct{}), uses: map[string]uiToolUse{}, files: map[string]struct{}{}}
	big := strings.Repeat("y", 100_000)
	for i := 0; i < 80; i++ {
		b.addEvent(uiEvent{Kind: "result", Text: big})
	}
	if b.evBytes > uiEventBytesCap || len(b.events) >= 80 || len(b.events) < 30 {
		t.Fatalf("byte cap: %d events, %d bytes", len(b.events), b.evBytes)
	}
	if last := b.events[len(b.events)-1]; last.Seq != 80 {
		t.Fatalf("newest event lost: %d", last.Seq)
	}
	sum := 0
	for _, e := range b.events {
		sum += uiEventSize(e)
	}
	if sum != b.evBytes {
		t.Fatalf("byte count drifted: %d vs %d", sum, b.evBytes)
	}
	// One huge event is still kept (the newest is never dropped).
	c := &uiAgent{tokens: &uiTokenPool{}, notify: make(chan struct{}), uses: map[string]uiToolUse{}, files: map[string]struct{}{}}
	c.addEvent(uiEvent{Kind: "result", Text: strings.Repeat("z", uiEventBytesCap+10)})
	if len(c.events) != 1 {
		t.Fatalf("lone event dropped: %d", len(c.events))
	}
	// eventsSince finds the right slice with the binary search.
	if evs, _ := a.eventsSince(uiEventCap + 20); len(evs) != 5 || evs[0].Seq != uiEventCap+21 {
		t.Fatalf("eventsSince = %d first %d", len(evs), evs[0].Seq)
	}
	if evs, _ := a.eventsSince(0); len(evs) != uiEventCap {
		t.Fatalf("eventsSince(0) = %d", len(evs))
	}
	if evs, _ := a.eventsSince(10_000); len(evs) != 0 {
		t.Fatalf("eventsSince(future) = %d", len(evs))
	}
}

func TestToolCallsAreForgottenOnceAnswered(t *testing.T) {
	a := &uiAgent{tokens: &uiTokenPool{}, notify: make(chan struct{}), uses: map[string]uiToolUse{}, files: map[string]struct{}{}, worktree: "/w"}
	for i := 0; i < uiUsesCap+50; i++ { // calls that never return stay under the cap
		a.applyParsed(uiParsed{Uses: map[string]uiToolUse{fmt.Sprintf("u%d", i): {Name: "Read"}}})
	}
	if len(a.uses) > uiUsesCap {
		t.Fatalf("uses = %d", len(a.uses))
	}
	b := &uiAgent{tokens: &uiTokenPool{}, notify: make(chan struct{}), uses: map[string]uiToolUse{}, files: map[string]struct{}{}, worktree: "/w"}
	for i := 0; i < 100; i++ {
		id := fmt.Sprintf("c%d", i)
		b.applyParsed(uiParsed{Uses: map[string]uiToolUse{id: {Name: "Read"}}})
		b.applyParsed(uiParsed{Results: []uiToolResult{{ID: id}}})
	}
	if len(b.uses) != 0 || len(b.openTools) != 0 {
		t.Fatalf("answered calls kept: uses %d open %d", len(b.uses), len(b.openTools))
	}
}

func TestTaskSessionsAreCapped(t *testing.T) {
	var list []uiTaskSession
	list = append(list, uiTaskSession{ID: "origin", Role: "origin"})
	for i := 0; i < uiTaskSessions+30; i++ {
		list = append(list, uiTaskSession{ID: fmt.Sprintf("s%d", i), Role: "run"})
	}
	got := uiCapSessions(list)
	if len(got) != uiTaskSessions || got[0].ID != "origin" || got[len(got)-1].ID != fmt.Sprintf("s%d", uiTaskSessions+29) || got[1].ID != "s31" {
		t.Fatalf("cap: len %d first %s second %s last %s", len(got), got[0].ID, got[1].ID, got[len(got)-1].ID)
	}
	short := list[:5]
	if len(uiCapSessions(short)) != 5 {
		t.Fatal("a short list changed")
	}
	runs := list[1:]
	if g := uiCapSessions(runs); len(g) != uiTaskSessions || g[0].ID != "s30" {
		t.Fatalf("no origin: len %d first %s", len(g), g[0].ID)
	}
}

func TestCodexLimitsAreCachedAndNeverBlock(t *testing.T) {
	clk := &uiFakeClock{t: time.Unix(5000, 0)}
	c := &uiCodexLimitsCache{Now: clk.now}
	var scans atomic.Int32
	release := make(chan struct{})
	scan := func() *uiSnapshot {
		n := scans.Add(1)
		if n == 1 {
			<-release // the first scan is slow
		}
		return &uiSnapshot{Agent: fmt.Sprintf("scan%d", n)}
	}
	start := time.Now()
	if got := c.get(scan); got != nil {
		t.Fatalf("cold slow scan answered %+v", got)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("cold request blocked %s", time.Since(start))
	}
	if got := c.get(scan); got != nil || scans.Load() != 1 { // still running: no second scan
		t.Fatalf("second cold = %+v scans %d", got, scans.Load())
	}
	close(release)
	deadline := time.Now().Add(3 * time.Second)
	for {
		if got := c.get(scan); got != nil && got.Agent == "scan1" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("scan result never arrived")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if scans.Load() != 1 {
		t.Fatalf("scans = %d", scans.Load())
	}
	clk.add(uiCodexLimitsTTL + time.Second) // past the TTL: the kept answer is served, a refresh starts
	if got := c.get(scan); got == nil || got.Agent != "scan1" {
		t.Fatalf("stale answer = %+v", got)
	}
	deadline = time.Now().Add(3 * time.Second)
	for scans.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	for {
		if got := c.get(scan); got != nil && got.Agent == "scan2" {
			break
		}
		if time.Now().After(deadline.Add(3 * time.Second)) {
			t.Fatal("refresh never landed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestVersionNowDoesNotWaitForTheProgram(t *testing.T) {
	saved := uiHarnessVersion
	release := make(chan struct{})
	uiHarnessVersion = func(agent string) string { <-release; return "9.9" }
	t.Cleanup(func() { uiHarnessVersion = saved })
	uiVersionMu.Lock()
	delete(uiVersionCache, "zz-test-agent")
	uiVersionMu.Unlock()
	start := time.Now()
	if got := uiHarnessVersionNow("zz-test-agent"); got != "" {
		t.Fatalf("slow cold probe answered %q", got)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("request waited %s for the probe", time.Since(start))
	}
	close(release)
	// A stub that answers quickly is returned at once even when nothing is kept.
	uiHarnessVersion = func(string) string { return "1.2" }
	deadline := time.Now().Add(3 * time.Second)
	for uiHarnessVersionNow("zz-test-agent2") != "1.2" {
		if time.Now().After(deadline) {
			t.Fatal("quick probe never answered")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCollabAndSnapshotCachesStayBounded(t *testing.T) {
	m := &uiManager{agents: map[string]*uiAgent{}, alerted: map[string]struct{}{}}
	for i := 0; i < uiSnapCacheCap+50; i++ {
		m.snapMu.Lock()
		if m.snapCache == nil {
			m.snapCache = map[string]struct {
				at   time.Time
				snap uiSnapshot
			}{}
		}
		m.snapMu.Unlock()
		m.snapshotFor("cursor", fmt.Sprintf("/tmp/zz-bound-%d", i))
	}
	m.snapMu.Lock()
	n := len(m.snapCache)
	m.snapMu.Unlock()
	if n > uiSnapCacheCap {
		t.Fatalf("snapCache = %d", n)
	}
}

// Timing: with 1000 sessions on disk a kept library answers fast, far under what a rebuild costs. The bounds are
// generous so a loaded machine does not make it flaky.
func TestLibraryWarmTimingWith1000Sessions(t *testing.T) {
	if testing.Short() {
		t.Skip("builds 1000 transcripts")
	}
	if raceEnabled {
		t.Skip("timing budget is meaningless under the race detector")
	}
	srv, m, repo := uiTestServer(t, true)
	saved := uiListProcs
	uiListProcs = func() []uiProc { return nil }
	t.Cleanup(func() { uiListProcs = saved })
	uiWriteSessionFixture(t, filepath.Join(ConfigDir(), "projects", "enc"), repo, uiPerfSessions)
	for i := 0; i < 6; i++ { // index everything: 200 sessions per call
		m.indexSessions(200)
	}
	if _, err := m.libCache.Get(m.libraryBuild); err != nil {
		t.Fatal(err)
	}
	var worst time.Duration
	for i := 0; i < 10; i++ {
		start := time.Now()
		res := uiDo(t, "GET", srv.URL+"/api/sessions/library", nil, func(r *http.Request) { uiAuthed(r); r.Header.Set("Accept-Encoding", "gzip") })
		b, _ := io.ReadAll(res.Body)
		if d := time.Since(start); d > worst {
			worst = d
		}
		if res.StatusCode != 200 || len(b) < 1000 {
			t.Fatalf("library = %d, %d bytes", res.StatusCode, len(b))
		}
	}
	t.Logf("worst warm library call over 10: %s", worst)
	if worst > 1500*time.Millisecond {
		t.Fatalf("a kept library took %s", worst)
	}
	if _, err := os.Stat(ConfigDir()); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkLibraryWarm(b *testing.B) {
	home := b.TempDir()
	b.Setenv("HOME", home)
	b.Setenv("CLAUDE_CONFIG_DIR", "")
	uiWriteSessionFixture(b, filepath.Join(home, ".claude", "projects", "enc"), filepath.Join(home, "work"), uiPerfSessions)
	m := newUIManager(uiConfig{MaxAgents: 2})
	m.libCache.TTL, m.libCache.MinRefresh = time.Hour, time.Hour
	for i := 0; i < 6; i++ {
		m.indexSessions(200)
	}
	if _, err := m.libCache.Get(m.libraryBuild); err != nil {
		b.Fatal(err)
	}
	h := newUIServer(m, uiTestToken, true)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest("GET", "/api/sessions/library", nil)
		req.Header.Set("Authorization", "Bearer "+uiTestToken)
		req.Header.Set("Accept-Encoding", "gzip")
		req.Header.Set("X-Cully-UI", "1")
		req.Host = "localhost:7777"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 200 {
			b.Fatal(rec.Code)
		}
	}
}

func BenchmarkLibraryRebuild(b *testing.B) {
	home := b.TempDir()
	b.Setenv("HOME", home)
	b.Setenv("CLAUDE_CONFIG_DIR", "")
	uiWriteSessionFixture(b, filepath.Join(home, ".claude", "projects", "enc"), filepath.Join(home, "work"), uiPerfSessions)
	m := newUIManager(uiConfig{MaxAgents: 2})
	for i := 0; i < 6; i++ {
		m.indexSessions(200)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := m.libraryBuild(); err != nil {
			b.Fatal(err)
		}
	}
}

// Invalidate runs while Get reads the error path; under -race this caught an unlocked read of c.hard.
func TestSWRGetRacesInvalidateWithFailingBuild(t *testing.T) {
	c := &uiSWR{TTL: time.Second}
	build := func() ([]byte, error) { return nil, fmt.Errorf("boom") }
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_, _ = c.Get(build)
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				c.Invalidate()
			}
		}()
	}
	wg.Wait()
	c.Wait()
}
