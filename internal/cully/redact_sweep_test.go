package cully

import (
	"strings"
	"testing"
)

func TestRedactSecretsCoversCommonSecretShapes(t *testing.T) {
	cases := map[string]string{
		"authorization header": "Authorization: Bearer sk-live-abcdef123456",
		"bare bearer":          "curl -H 'x' Bearer ghp_abcdef123456",
		"json token":           `{"token": "abcdef123456"}`,
		"json api key":         `{"api_key":"abcdef123456"}`,
		"env password":         "DB_PASSWORD=hunter2hunter2",
		"auth bearer lower":    "authorization=bearer abcdef123456",
	}
	for name, in := range cases {
		out := redactSecrets(in)
		for _, secret := range []string{"sk-live-abcdef123456", "ghp_abcdef123456", "abcdef123456", "hunter2hunter2"} {
			if strings.Contains(in, secret) && strings.Contains(out, secret) {
				t.Errorf("%s: secret %q survived: %q", name, secret, out)
			}
		}
	}
}
