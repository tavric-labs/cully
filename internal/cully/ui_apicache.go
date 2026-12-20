package cully

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Answers the page asks for every few seconds and that are expensive to build (the session library walks every
// transcript, the setup state adds a usage tally on top) are kept as a ready-made JSON body. A request gets the
// kept body at once. When it is older than its time to live, or something marked it stale, one background build
// refreshes it (stale-while-revalidate); no second build starts while one runs. Only a missing body, or one a
// change you made invalidated, makes a request wait, because the page must see its own change.

// uiSWRBody is one built answer: the JSON, its gzip form for clients that accept it, and a strong ETag.
type uiSWRBody struct {
	JSON, Gzip []byte
	ETag       string
	at         time.Time
	soft, hard uint64 // the invalidation counters the build started under
}

// uiSWR is a stale-while-revalidate cache for one answer. The zero value works; Now defaults to time.Now.
type uiSWR struct {
	TTL        time.Duration // age after which a request starts a background refresh
	MinRefresh time.Duration // age before a soft invalidation may start one (0 means TTL)
	Now        func() time.Time

	mu       sync.Mutex
	cur      *uiSWRBody
	soft     uint64
	hard     uint64
	inflight chan struct{}
	lastErr  error
	builds   int // how many builds ran, for tests
}

func (c *uiSWR) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Stale marks the kept body out of date without making requests wait: the next request still gets it and
// starts a refresh once it is MinRefresh old. Use it for changes that happen in the background.
func (c *uiSWR) Stale() {
	c.mu.Lock()
	c.soft++
	c.mu.Unlock()
}

// Invalidate drops the kept body: the next request waits for a fresh build. Use it after a change the owner
// made, so the page never shows the state from before it.
func (c *uiSWR) Invalidate() {
	c.mu.Lock()
	c.hard++
	c.mu.Unlock()
}

// Builds is how many times the build function has run.
func (c *uiSWR) Builds() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.builds
}

// Wait returns once no background build is running.
func (c *uiSWR) Wait() {
	c.mu.Lock()
	ch := c.inflight
	c.mu.Unlock()
	if ch != nil {
		<-ch
	}
}

// startLocked begins the one background build, if none runs. It returns the channel closed when it ends.
func (c *uiSWR) startLocked(build func() ([]byte, error)) chan struct{} {
	if c.inflight != nil {
		return c.inflight
	}
	ch := make(chan struct{})
	c.inflight = ch
	soft, hard := c.soft, c.hard
	go func() {
		raw, err := build()
		var b *uiSWRBody
		if err == nil {
			b = uiNewSWRBody(raw)
			b.soft, b.hard = soft, hard
		}
		c.mu.Lock()
		c.builds++
		if err == nil {
			b.at = c.now()
			c.cur, c.lastErr = b, nil
		} else {
			c.lastErr = err
		}
		c.inflight = nil
		c.mu.Unlock()
		close(ch)
	}()
	return ch
}

func uiNewSWRBody(raw []byte) *uiSWRBody {
	sum := sha256.Sum256(raw)
	b := &uiSWRBody{JSON: raw, ETag: `"` + hex.EncodeToString(sum[:12]) + `"`}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(raw)
	_ = zw.Close()
	b.Gzip = buf.Bytes()
	return b
}

// Get returns the kept body, building it first only when there is none or an invalidation dropped it.
func (c *uiSWR) Get(build func() ([]byte, error)) (*uiSWRBody, error) {
	minRefresh := c.MinRefresh
	if minRefresh == 0 {
		minRefresh = c.TTL
	}
	for {
		c.mu.Lock()
		b := c.cur
		if b != nil && b.hard == c.hard {
			age := c.now().Sub(b.at)
			if age >= c.TTL || (b.soft != c.soft && age >= minRefresh) {
				c.startLocked(build)
			}
			c.mu.Unlock()
			return b, nil
		}
		ch := c.startLocked(build)
		c.mu.Unlock()
		<-ch
		c.mu.Lock()
		err, cur, hard := c.lastErr, c.cur, c.hard
		c.mu.Unlock()
		if err != nil && (cur == nil || cur.hard != hard) {
			return nil, err
		}
	}
}

// uiEncodeJSON encodes v the way uiJSON does.
func uiEncodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// uiServeSWR answers with a kept body: 304 when the client already has it, gzip when it accepts that.
func uiServeSWR(w http.ResponseWriter, r *http.Request, c *uiSWR, build func() ([]byte, error)) {
	b, err := c.Get(build)
	if err != nil {
		uiError(w, http.StatusInternalServerError, "could not build the answer")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-cache, private")
	h.Add("Vary", "Accept-Encoding")
	gz := strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && r.Method != http.MethodHead
	tag := b.ETag
	if gz {
		tag = tag[:len(tag)-1] + `-gzip"`
	}
	h.Set("ETag", tag)
	if uiETagMatch(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if gz {
		h.Set("Content-Encoding", "gzip")
		h.Set("Content-Length", strconv.Itoa(len(b.Gzip)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(b.Gzip)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(b.JSON)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b.JSON)
}

// uiConditionalJSON gives every GET answer that is JSON a strong ETag (a hash of the encoded body) and
// answers If-None-Match with 304 and no body. Anything else (the event stream, text, files, errors, other
// methods) passes through untouched and still flushes, and an answer that already set its own ETag is left
// alone. It sits outside the gzip layer, so the hash is of the JSON a client would read. Gzipped answers
// carry a "-gzip" suffix on the tag, as the representation differs.
func uiConditionalJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}
		cw := &uiCondWriter{ResponseWriter: w, r: r}
		next.ServeHTTP(cw, r)
		cw.finish()
	})
}

type uiCondWriter struct {
	http.ResponseWriter
	r       *http.Request
	started bool
	buffer  bool
	code    int
	buf     bytes.Buffer
}

func (c *uiCondWriter) start(code int) {
	if c.started {
		return
	}
	c.started = true
	h := c.Header()
	c.code = code
	if code == http.StatusOK && strings.HasPrefix(h.Get("Content-Type"), "application/json") && h.Get("ETag") == "" && h.Get("Content-Encoding") == "" {
		c.buffer = true // Cache-Control is left as the server set it (no-store): the tag only serves clients that revalidate on their own
		return
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *uiCondWriter) WriteHeader(code int) { c.start(code) }

func (c *uiCondWriter) Write(b []byte) (int, error) {
	if !c.started {
		if c.Header().Get("Content-Type") == "" {
			c.Header().Set("Content-Type", http.DetectContentType(b))
		}
		c.start(http.StatusOK)
	}
	if c.buffer {
		return c.buf.Write(b)
	}
	return c.ResponseWriter.Write(b)
}

func (c *uiCondWriter) Flush() {
	if c.buffer { // a JSON answer is sent whole at the end
		return
	}
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (c *uiCondWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

func (c *uiCondWriter) finish() {
	if !c.started {
		c.start(http.StatusOK)
	}
	if !c.buffer {
		return
	}
	sum := sha256.Sum256(c.buf.Bytes())
	tag := `"` + hex.EncodeToString(sum[:12]) + `"`
	h := c.Header()
	if strings.Contains(c.r.Header.Get("Accept-Encoding"), "gzip") {
		tag = tag[:len(tag)-1] + `-gzip"`
	}
	h.Set("ETag", tag)
	h.Add("Vary", "Accept-Encoding")
	if uiETagMatch(c.r.Header.Get("If-None-Match"), tag) {
		c.ResponseWriter.WriteHeader(http.StatusNotModified)
		return
	}
	c.ResponseWriter.WriteHeader(http.StatusOK)
	_, _ = c.ResponseWriter.Write(c.buf.Bytes())
}

// uiOnReplyWriter runs fn once, just before the reply starts.
type uiOnReplyWriter struct {
	http.ResponseWriter
	fn   func()
	done bool
}

func (o *uiOnReplyWriter) fire() {
	if !o.done {
		o.done = true
		o.fn()
	}
}

func (o *uiOnReplyWriter) WriteHeader(code int) { o.fire(); o.ResponseWriter.WriteHeader(code) }

func (o *uiOnReplyWriter) Write(b []byte) (int, error) { o.fire(); return o.ResponseWriter.Write(b) }

func (o *uiOnReplyWriter) Flush() {
	if f, ok := o.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (o *uiOnReplyWriter) Unwrap() http.ResponseWriter { return o.ResponseWriter }

// prewarmAPI builds the answers a page load asks for first, once, in the background, so the first request
// does not pay for a CLI start or a walk over every transcript.
func (m *uiManager) prewarmAPI() {
	for _, agent := range []string{"claude", "codex", "cursor"} {
		go uiHarnessVersionNow(agent)
	}
	go m.codexLim.get(uiCodexLimitsScan)
	_, _ = m.libCache.Get(m.libraryBuild)
}
