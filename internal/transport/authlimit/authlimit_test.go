package authlimit

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestBackoffAndReset(t *testing.T) {
	now := time.Unix(1000, 0)
	l := New()
	l.now = func() time.Time { return now }
	for i := 0; i < freeFailures-1; i++ {
		l.Fail("a")
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("blocked after %d failures", i+1)
		}
	}
	l.Fail("a")
	if ok, wait := l.Allow("a"); ok || wait != 2*time.Second {
		t.Fatalf("ok=%v wait=%v", ok, wait)
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("other client blocked")
	}
	now = now.Add(3 * time.Second)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("still blocked after backoff")
	}
	l.Fail("a")
	if _, wait := l.Allow("a"); wait != 4*time.Second {
		t.Fatalf("backoff did not double: %v", wait)
	}
	l.Succeed("a")
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("success did not clear")
	}
}

func TestForwardedHeadersOnlyTrustedFromLoopback(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.9:5000"
	r.Header.Set("X-Forwarded-For", "1.2.3.4")
	r.Header.Set("X-Forwarded-Proto", "https")
	if ClientIP(r) != "203.0.113.9" || HTTPS(r) {
		t.Fatalf("untrusted peer headers honored: %s %v", ClientIP(r), HTTPS(r))
	}
	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("X-Forwarded-For", "9.9.9.9, 1.2.3.4")
	if ClientIP(r) != "1.2.3.4" || !HTTPS(r) {
		t.Fatalf("loopback proxy headers ignored: %s %v", ClientIP(r), HTTPS(r))
	}
}
