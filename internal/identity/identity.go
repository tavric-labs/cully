// Package identity verifies OAuth bearer tokens against a configured resource.
package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Agent-Hellboy/mcp-auth/auth-client/go/mcpauth"
	"github.com/golang-jwt/jwt/v5"
	"github.com/modelcontextprotocol/go-sdk/auth"
)

// ValidOwner reports whether s is an acceptable owner subject: 1-512 bytes,
// no leading or trailing space and no control characters.
func ValidOwner(s string) bool {
	return s != "" && len(s) <= 512 && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

func NewVerifier(_ context.Context, issuer, resource, jwksURL string) (auth.TokenVerifier, error) {
	verifier := &mcpauth.JWTVerifier{Issuer: issuer, Audience: resource, JWKSURL: jwksURL,
		HTTPClient: &http.Client{Timeout: 10 * time.Second, Transport: jwksStrings{http.DefaultTransport}}}
	return func(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		claims, err := verifier.VerifyContext(ctx, token)
		if err != nil || !ValidOwner(claims.Subject) {
			return nil, auth.ErrInvalidToken
		}
		exp, ok := claims.Raw["exp"].(float64)
		if !ok {
			return nil, auth.ErrInvalidToken
		}
		scopes := make([]string, 0, len(claims.Scopes))
		for scope := range claims.Scopes {
			scopes = append(scopes, scope)
		}
		sort.Strings(scopes)
		return &auth.TokenInfo{UserID: claims.Subject, Expiration: time.Unix(int64(exp), 0), Scopes: scopes}, nil
	}, nil
}
func Verifier(key jwt.Keyfunc, issuer, resource string) auth.TokenVerifier {
	return func(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		claims := jwt.MapClaims{}
		_, err := jwt.ParseWithClaims(token, claims, key, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(issuer), jwt.WithAudience(resource), jwt.WithExpirationRequired())
		if err != nil {
			return nil, auth.ErrInvalidToken
		}
		subject, err := claims.GetSubject()
		if err != nil || !ValidOwner(subject) {
			return nil, auth.ErrInvalidToken
		}
		expiration, err := claims.GetExpirationTime()
		if err != nil || expiration == nil {
			return nil, auth.ErrInvalidToken
		}
		scopes := []string{}
		switch value := claims["scope"].(type) {
		case string:
			scopes = strings.Fields(value)
		case []any:
			for _, v := range value {
				if s, ok := v.(string); ok {
					scopes = append(scopes, s)
				}
			}
		}
		return &auth.TokenInfo{UserID: subject, Expiration: expiration.Time, Scopes: scopes}, nil
	}
}

// jwksStrings keeps only the string-valued fields of each key in a JWKS response. The mcp-auth client
// decodes every key as map[string]string, so a provider that publishes an array field such as Keycloak's
// "x5c" would make every token fail; the fields it needs (kty, kid, use, alg, n, e) are all strings.
type jwksStrings struct{ next http.RoundTripper }

func (t jwksStrings) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(r)
	if err != nil || resp.StatusCode != http.StatusOK {
		return resp, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var in struct {
		Keys []map[string]any `json:"keys"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, fmt.Errorf("JWKS JSON: %w", err)
	}
	out := struct {
		Keys []map[string]string `json:"keys"`
	}{Keys: []map[string]string{}}
	for _, key := range in.Keys {
		kept := map[string]string{}
		for name, value := range key {
			if text, ok := value.(string); ok {
				kept[name] = text
			}
		}
		out.Keys = append(out.Keys, kept)
	}
	rewritten, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(rewritten))
	resp.ContentLength = int64(len(rewritten))
	resp.Header.Del("Content-Length")
	return resp, nil
}
