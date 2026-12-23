package cully

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/mcp-runtime/cully/internal/identity"
)

type relayIssuer struct {
	key      *rsa.PrivateKey
	srv      *httptest.Server
	resource string
}

func newRelayIssuer(t *testing.T) *relayIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	iss := &relayIssuer{key: key}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/jwks.json", func(w http.ResponseWriter, r *http.Request) {
		e := big.NewInt(int64(key.E)).Bytes()
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "use": "sig", "alg": "RS256", "kid": "k1",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(e)}}})
	})
	iss.srv = httptest.NewServer(mux)
	t.Cleanup(iss.srv.Close)
	return iss
}

func (i *relayIssuer) token(t *testing.T, aud, sub, scope string, exp time.Duration) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": i.srv.URL, "aud": aud, "sub": sub, "scope": scope,
		"exp": time.Now().Add(exp).Unix(), "iat": time.Now().Unix()})
	tok.Header["kid"] = "k1"
	s, err := tok.SignedString(i.key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// oauthRig is a relay that takes tokens from a fake issuer, for one allowed account.
func oauthRig(t *testing.T) (*relayRig, *relayIssuer) {
	t.Helper()
	rg := newRelayRig(t)
	iss := newRelayIssuer(t)
	iss.resource = "https://relay.example"
	verify, err := identity.NewVerifier(t.Context(), iss.srv.URL, iss.resource, iss.srv.URL+"/.well-known/jwks.json")
	if err != nil {
		t.Fatal(err)
	}
	rg.rs.oauth = &relayOAuth{verify: verify, issuer: iss.srv.URL, resource: iss.resource, allow: map[string]bool{"owner-1": true}, scopes: true}
	return rg, iss
}

func TestRelayOAuthAcceptsAllowedAccount(t *testing.T) {
	rg, iss := oauthRig(t)
	tok := iss.token(t, iss.resource, "owner-1", "tools:read tools:write", time.Hour)
	if code, b := rg.do("GET", "/webhook/tasks", tok, nil); code != 200 {
		t.Fatalf("list with a valid token = %d %s", code, b)
	}
	rg.register("desk")
	if code, b := rg.do("POST", "/webhook/task", tok, map[string]string{"prompt": "hello"}); code != 201 {
		t.Fatalf("start with a valid token = %d %s", code, b)
	}
}

func TestRelayOAuthRefusals(t *testing.T) {
	for _, c := range []struct {
		name         string
		method, path string
		token        func(*testing.T, *relayIssuer, *relayRig) string
		want         int
	}{
		{"another account in the same realm", "GET", "/webhook/tasks", func(t *testing.T, i *relayIssuer, _ *relayRig) string {
			return i.token(t, i.resource, "someone-else", "tools:read tools:write", time.Hour)
		}, 403},
		{"a token minted for another resource", "GET", "/webhook/tasks", func(t *testing.T, i *relayIssuer, _ *relayRig) string {
			return i.token(t, "https://other.example", "owner-1", "tools:read tools:write", time.Hour)
		}, 401},
		{"an expired token", "GET", "/webhook/tasks", func(t *testing.T, i *relayIssuer, _ *relayRig) string {
			return i.token(t, i.resource, "owner-1", "tools:read", -time.Minute)
		}, 401},
		{"a token signed by another key", "GET", "/webhook/tasks", func(t *testing.T, i *relayIssuer, _ *relayRig) string {
			// Same issuer, audience, subject and key id, but signed with a key the issuer never published.
			forged := &relayIssuer{key: newRelayIssuer(t).key, srv: i.srv}
			return forged.token(t, i.resource, "owner-1", "tools:read tools:write", time.Hour)
		}, 401},
		{"a read-only token cannot change anything", "POST", "/webhook/task", func(t *testing.T, i *relayIssuer, _ *relayRig) string {
			return i.token(t, i.resource, "owner-1", "tools:read", time.Hour)
		}, 403},
		{"a token with no tools scope", "GET", "/webhook/tasks", func(t *testing.T, i *relayIssuer, _ *relayRig) string {
			return i.token(t, i.resource, "owner-1", "openid profile", time.Hour)
		}, 403},
		{"the old app secret", "GET", "/webhook/tasks", func(t *testing.T, _ *relayIssuer, rg *relayRig) string { return rg.app }, 401},
		{"no token", "GET", "/webhook/tasks", func(*testing.T, *relayIssuer, *relayRig) string { return "" }, 401},
	} {
		t.Run(c.name, func(t *testing.T) {
			rg, iss := oauthRig(t) // its own relay: repeated failures trip the rate limiter
			if code, b := rg.do(c.method, c.path, c.token(t, iss, rg), map[string]string{"prompt": "x"}); code != c.want {
				t.Fatalf("got %d %s, want %d", code, b, c.want)
			}
		})
	}
}

func TestRelayOAuthChallengeAndMetadata(t *testing.T) {
	rg, iss := oauthRig(t)
	req, _ := http.NewRequest("GET", rg.srv.URL+"/webhook/tasks", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if ch := res.Header.Get("WWW-Authenticate"); res.StatusCode != 401 || !strings.Contains(ch, iss.resource+"/.well-known/oauth-protected-resource") {
		t.Fatalf("challenge = %d %q", res.StatusCode, ch)
	}
	code, b := rg.do("GET", "/.well-known/oauth-protected-resource", "", nil)
	var meta struct {
		Resource string   `json:"resource"`
		Servers  []string `json:"authorization_servers"`
	}
	if code != 200 || json.Unmarshal(b, &meta) != nil || meta.Resource != iss.resource || len(meta.Servers) != 1 || meta.Servers[0] != iss.srv.URL {
		t.Fatalf("metadata = %d %s", code, b)
	}
	// The host side keeps its own secret: a machine has no browser to log in with.
	if code, _ := rg.do("GET", "/relay/commands?host=desk", rg.hos, nil); code != 200 {
		t.Fatalf("host secret = %d, want 200", code)
	}
	// Without OAuth there is no metadata to serve.
	plain := newRelayRig(t)
	if code, _ := plain.do("GET", "/.well-known/oauth-protected-resource", "", nil); code != 404 {
		t.Fatalf("metadata without oauth = %d, want 404", code)
	}
}

// A plain OIDC provider such as Keycloak issues tokens with no tools scopes; with the scope check off,
// the audience and the allow-list are what admit a request.
func TestRelayOAuthWithoutScopeCheck(t *testing.T) {
	rg, iss := oauthRig(t)
	rg.rs.oauth.scopes = false
	tok := iss.token(t, iss.resource, "owner-1", "openid profile email", time.Hour)
	rg.register("desk")
	if code, b := rg.do("GET", "/webhook/tasks", tok, nil); code != 200 {
		t.Fatalf("read without tools scopes = %d %s", code, b)
	}
	if code, b := rg.do("POST", "/webhook/task", tok, map[string]string{"prompt": "hi"}); code != 201 {
		t.Fatalf("write without tools scopes = %d %s", code, b)
	}
	other := iss.token(t, iss.resource, "someone-else", "openid", time.Hour)
	if code, _ := rg.do("GET", "/webhook/tasks", other, nil); code != 403 {
		t.Fatalf("another account without the scope check = %d, want 403", code)
	}
}
