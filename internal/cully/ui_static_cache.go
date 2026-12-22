package cully

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// uiStaticCache serves the embedded page assets with a revalidation validator
// and gzip. The assets are baked into the binary, so the build ID is a correct
// ETag for every one of them: a browser keeps its copy and asks again with
// If-None-Match, and a restart onto a new build gives a new tag. "no-cache"
// (not "no-store") lets the browser keep the copy but never use it unchecked,
// so an upgraded server is never shadowed by a stale script.
func uiStaticCache(next http.Handler, build string) http.Handler {
	etag := `"` + build + `"`
	var mu sync.Mutex
	zipped := map[string]*uiZipped{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		cacheControl := "no-cache"
		if h.Get("Cache-Control") == uiDiagramCacheControl {
			cacheControl = uiDiagramCacheControl
		}
		h.Set("Cache-Control", cacheControl)
		h.Set("ETag", etag)
		h.Add("Vary", "Accept-Encoding")
		if uiETagMatch(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") || r.Header.Get("Range") != "" {
			next.ServeHTTP(w, r)
			return
		}
		key := r.URL.Path
		mu.Lock()
		z, ok := zipped[key]
		mu.Unlock()
		if !ok {
			rec := &uiRecorder{header: http.Header{}, status: http.StatusOK}
			next.ServeHTTP(rec, r)
			z = &uiZipped{status: rec.status, header: rec.header}
			if rec.status == http.StatusOK && uiCompressible(rec.header.Get("Content-Type")) && rec.body.Len() > 512 {
				var out bytes.Buffer
				zw, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
				_, _ = zw.Write(rec.body.Bytes())
				_ = zw.Close()
				z.body, z.gz = out.Bytes(), true
			} else {
				z.body = rec.body.Bytes()
			}
			// only real assets are remembered: the set of embedded files is fixed, so this stays small
			if rec.status == http.StatusOK {
				mu.Lock()
				zipped[key] = z
				mu.Unlock()
			}
		}
		for k, v := range z.header {
			if k == "Content-Length" {
				continue
			}
			h[k] = v
		}
		h.Set("Cache-Control", cacheControl)
		h.Set("ETag", etag)
		if z.gz {
			h.Set("Content-Encoding", "gzip")
		}
		h.Set("Content-Length", strconv.Itoa(len(z.body)))
		w.WriteHeader(z.status)
		if r.Method != http.MethodHead {
			_, _ = w.Write(z.body)
		}
	})
}

type uiZipped struct {
	status int
	header http.Header
	body   []byte
	gz     bool
}

type uiRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *uiRecorder) Header() http.Header         { return r.header }
func (r *uiRecorder) WriteHeader(code int)        { r.status = code }
func (r *uiRecorder) Write(b []byte) (int, error) { return r.body.Write(b) }

func uiCompressible(ct string) bool {
	return strings.HasPrefix(ct, "text/") || strings.Contains(ct, "javascript") || strings.Contains(ct, "json") || strings.Contains(ct, "svg") || strings.Contains(ct, "xml")
}

func uiETagMatch(header, etag string) bool {
	for _, p := range strings.Split(header, ",") {
		p = strings.TrimSpace(p)
		if p == "*" || strings.TrimPrefix(p, "W/") == etag {
			return true
		}
	}
	return false
}

// uiGzipJSON compresses JSON answers for clients that accept gzip. The task list the page polls every two
// seconds is mostly repeated field names and shrinks about tenfold. Anything else (the event stream, files,
// errors in plain text) passes through untouched, and flushing still works for streams.
func uiGzipJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		g := &uiGzipWriter{ResponseWriter: w}
		defer g.finish()
		next.ServeHTTP(g, r)
	})
}

type uiGzipWriter struct {
	http.ResponseWriter
	zw      *gzip.Writer
	started bool
}

func (g *uiGzipWriter) start(code int) {
	if g.started {
		return
	}
	g.started = true
	h := g.Header()
	if strings.HasPrefix(h.Get("Content-Type"), "application/json") && h.Get("Content-Encoding") == "" && code != http.StatusNoContent && code != http.StatusNotModified {
		h.Set("Content-Encoding", "gzip")
		h.Add("Vary", "Accept-Encoding")
		h.Del("Content-Length")
		g.zw = gzip.NewWriter(g.ResponseWriter)
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *uiGzipWriter) WriteHeader(code int) { g.start(code) }

func (g *uiGzipWriter) Write(b []byte) (int, error) {
	if !g.started {
		if g.Header().Get("Content-Type") == "" {
			g.Header().Set("Content-Type", http.DetectContentType(b))
		}
		g.start(http.StatusOK)
	}
	if g.zw != nil {
		return g.zw.Write(b)
	}
	return g.ResponseWriter.Write(b)
}

func (g *uiGzipWriter) Flush() {
	if g.zw != nil {
		_ = g.zw.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *uiGzipWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

func (g *uiGzipWriter) finish() {
	if g.zw != nil {
		_ = g.zw.Close()
	}
}
