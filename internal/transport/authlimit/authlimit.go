// Package authlimit throttles repeated failed authentication per client address.
package authlimit

import (
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	freeFailures = 5
	maxBackoff   = 15 * time.Minute
	maxEntries   = 10000
	forgetAfter  = time.Hour
)

type entry struct {
	failures int
	blocked  time.Time
	last     time.Time
}

// Limiter counts failures per key. After a few free failures a key is refused for
// a delay that doubles with each further failure, up to a cap. A success clears it.
type Limiter struct {
	mu  sync.Mutex
	now func() time.Time
	m   map[string]*entry
}

func New() *Limiter { return &Limiter{now: time.Now, m: map[string]*entry{}} }

// Allow reports whether key may try now, and otherwise how long to wait.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.m[key]; e != nil {
		if wait := e.blocked.Sub(l.now()); wait > 0 {
			return false, wait
		}
	}
	return true, 0
}

// Fail records a failed attempt.
func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.m) >= maxEntries {
		for k, e := range l.m {
			if now.Sub(e.last) > forgetAfter {
				delete(l.m, k)
			}
		}
		if len(l.m) >= maxEntries {
			l.m = map[string]*entry{}
		}
	}
	e := l.m[key]
	if e == nil {
		e = &entry{}
		l.m[key] = e
	}
	e.failures++
	e.last = now
	if e.failures >= freeFailures {
		shift := e.failures - freeFailures + 1
		d := maxBackoff
		if shift < 10 {
			d = time.Duration(1<<shift) * time.Second
			if d > maxBackoff {
				d = maxBackoff
			}
		}
		e.blocked = now.Add(d)
	}
}

// Succeed clears key's failures.
func (l *Limiter) Succeed(key string) {
	l.mu.Lock()
	delete(l.m, key)
	l.mu.Unlock()
}

// Check refuses the request with 429 and Retry-After when its client is locked
// out, and reports whether the caller should continue.
func (l *Limiter) Check(w http.ResponseWriter, r *http.Request) bool {
	ok, wait := l.Allow(ClientIP(r))
	if ok {
		return true
	}
	secs := int(wait.Seconds()) + 1
	w.Header().Set("Retry-After", itoa(secs))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusTooManyRequests)
	_, _ = w.Write([]byte(`{"error":"too many failed sign-in attempts"}` + "\n"))
	return false
}

// Reject records a failed attempt by r's client and logs it (address and path only).
func (l *Limiter) Reject(r *http.Request) {
	ip := ClientIP(r)
	l.Fail(ip)
	log.Printf("cully: failed authentication from %s for %s", ip, r.URL.Path)
}

// Accept clears the failures of r's client.
func (l *Limiter) Accept(r *http.Request) { l.Succeed(ClientIP(r)) }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for ; n > 0; n /= 10 {
		i--
		b[i] = byte('0' + n%10)
	}
	return string(b[i:])
}

func peerLoopback(r *http.Request) (string, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return host, ip != nil && ip.IsLoopback()
}

// ClientIP is the peer address. When the peer is on loopback (a reverse proxy on
// the same host) the last X-Forwarded-For entry, which that proxy appended, is used.
func ClientIP(r *http.Request) string {
	host, lo := peerLoopback(r)
	if lo {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if last := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(last) != nil {
				return last
			}
		}
	}
	return host
}

// HTTPS reports whether the request reached the server over TLS, directly or
// through a loopback proxy that sets X-Forwarded-Proto: https.
func HTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if _, lo := peerLoopback(r); lo {
		for _, v := range strings.Split(r.Header.Get("X-Forwarded-Proto"), ",") {
			if strings.EqualFold(strings.TrimSpace(v), "https") {
				return true
			}
		}
	}
	return false
}
