package cully

import (
	"math/rand"
	"strings"
	"testing"
)

// Every secret below is generated from a fixed seed and is obviously fake.
func fakeSecrets(r *rand.Rand) map[string]string {
	const alnum = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	gen := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = alnum[r.Intn(len(alnum))]
		}
		return "FAKE" + string(b)
	}
	return map[string]string{
		"github-token": "ghp_" + gen(36),
		"openai-key":   "sk-" + gen(40),
		"bearer":       "Bearer " + gen(30) + "9",
		"assignment":   "password=" + gen(24),
		"api-key":      "api_key: " + gen(24),
		"private-key":  "-----BEGIN RSA PRIVATE KEY-----\n" + gen(60) + "\n-----END RSA PRIVATE KEY-----",
	}
}

// secretPart is the substring that must not survive redaction.
func secretPart(kind, s string) string {
	switch kind {
	case "assignment":
		return strings.TrimPrefix(s, "password=")
	case "api-key":
		return strings.TrimPrefix(s, "api_key: ")
	case "bearer":
		return strings.TrimPrefix(s, "Bearer ")
	case "private-key":
		return strings.Split(s, "\n")[1]
	}
	return s
}

func TestRedactorsIdempotentOnGeneratedSecrets(t *testing.T) {
	m := &uiManager{}
	redactors := map[string]func(string) string{
		"redactSecrets":      redactSecrets,
		"uiRedactParamsText": uiRedactParamsText,
		"uiApplyRedactRules": uiApplyRedactRules,
		"uiScrub":            func(s string) string { return uiScrub(s, nil) },
		"cleanOut":           func(s string) string { return m.cleanOut(s, 100000) },
		"uiRedactor.clean":   func(s string) string { return newUIRedactor(nil).clean(s) },
	}
	r := rand.New(rand.NewSource(169))
	for i := 0; i < 50; i++ {
		for kind, sec := range fakeSecrets(r) {
			text := "before " + sec + " after\nnext line"
			for name, f := range redactors {
				once := f(text)
				if twice := f(once); twice != once {
					t.Fatalf("%s not idempotent for %s:\nonce:  %q\ntwice: %q", name, kind, once, twice)
				}
			}
		}
	}
}

// The outbound and display scrubbers must each remove every secret class that
// the shared rules cover, and nothing may leak through a combination.
func TestRedactorsAgreeOnGeneratedSecrets(t *testing.T) {
	m := &uiManager{}
	// strong redactors are the ones every text that leaves the machine or reaches the browser passes through.
	strong := map[string]func(string) string{
		"uiScrub":            func(s string) string { return uiScrub(s, nil) },
		"uiRedactParamsText": uiRedactParamsText,
		"uiRedactor.clean":   func(s string) string { return newUIRedactor(nil).clean(s) },
	}
	// narrow redactors cover a subset by design; they must still agree on what they do cover.
	narrow := map[string]struct {
		f     func(string) string
		kinds []string
	}{
		"redactSecrets": {redactSecrets, []string{"bearer", "assignment", "api-key"}},
		"cleanOut":      {func(s string) string { return m.cleanOut(s, 100000) }, []string{"github-token", "assignment", "private-key"}},
	}
	r := rand.New(rand.NewSource(7))
	for i := 0; i < 50; i++ {
		secrets := fakeSecrets(r)
		for kind, sec := range secrets {
			text := "context " + sec + " tail"
			leak := secretPart(kind, sec)
			for name, f := range strong {
				if out := f(text); strings.Contains(out, leak) {
					t.Errorf("%s leaked a generated %s: %q", name, kind, out)
				}
			}
			for name, n := range narrow {
				for _, k := range n.kinds {
					if k != kind {
						continue
					}
					if out := n.f(text); strings.Contains(out, leak) {
						t.Errorf("%s leaked a generated %s: %q", name, kind, out)
					}
				}
			}
		}
		// all classes in one text: still nothing survives the strong redactors.
		var all []string
		for _, s := range secrets {
			all = append(all, s)
		}
		joined := strings.Join(all, " ; ")
		for name, f := range strong {
			out := f(joined)
			for kind, sec := range secrets {
				if strings.Contains(out, secretPart(kind, sec)) {
					t.Errorf("%s leaked %s in a combined text", name, kind)
				}
			}
		}
	}
}

func TestPEMAssignmentIsFullyRemoved(t *testing.T) {
	body := "MIIEvQIBADANBgkqhkiG9w0BAQEFAASC"
	pem := "-----BEGIN RSA PRIVATE KEY-----\n" + body + "\n-----END RSA PRIVATE KEY-----"
	for name, in := range map[string]string{
		"assignment colon": "secret: " + pem + " done",
		"assignment quote": `password="` + pem + `" done`,
		"json key":         `{"api_key": "` + pem + `"} done`,
		"bare pem":         "note " + pem + " done",
		"truncated pem":    "secret: -----BEGIN PRIVATE KEY-----\n" + body,
		"array value":      `secret: ["` + pem + `"] done`,
		"nested object":    `password: {"k": "` + pem + `"} done`,
		"escaped quotes":   `api_key=\"` + pem + `\" done`,
		"json escaped nl":  `{"secret":"-----BEGIN RSA PRIVATE KEY-----\\n` + body + `\\n-----END RSA PRIVATE KEY-----"}`,
	} {
		out := uiRemoveRiskySpans(in, "[removed]")
		if strings.Contains(out, body) || strings.Contains(out, "PRIVATE KEY") {
			t.Errorf("%s: key material survived: %q", name, out)
		}
	}
}

func TestLeftoverKeyFragmentIsRefusedOutbound(t *testing.T) {
	for _, in := range []string{"x RSA PRIVATE KEY-----\nMIIEvQ", "MIIEvQ\n-----END RSA PRIVATE KEY-----"} {
		if !uiHasRiskySpans(in) {
			t.Errorf("fragment %q would be sent", in)
		}
	}
	if uiHasRiskySpans("plain note about keys and passwords") {
		t.Error("harmless text refused")
	}
}

func TestPEMSurvivesNoRedactionOrder(t *testing.T) {
	body := "MIIEvQIBADANBgkqhkiG9w0BAQEFAASC"
	pem := "-----BEGIN RSA PRIVATE KEY-----\n" + body + "\n-----END RSA PRIVATE KEY-----"
	for name, in := range map[string]string{
		"env line":      "PRIVATE_KEY=" + pem + "\nafter",
		"secret colon":  "secret: " + pem,
		"password pair": `password="` + pem + `"`,
	} {
		for chain, out := range map[string]string{
			"uiScrub":       uiScrub(in, nil),
			"redactSecrets": redactSecrets(in),
			"detail chain":  uiRemoveRiskySpans(redactSecrets(in), "[redacted]"),
		} {
			if strings.Contains(out, body) || strings.Contains(out, "PRIVATE KEY-----") {
				t.Errorf("%s via %s: key material survived: %q", name, chain, out)
			}
		}
	}
}

func TestQuotedCredentialKeysAreCaughtAndCleanTextIsNotRefused(t *testing.T) {
	for _, in := range []string{
		`{"password": "hunter2hunter2"}`, `'api_key': 'abcdefgh12345678'`,
		`{\"secret\":\"abcdefgh12345678\"}`, `access_token = "abcdefgh12345678"`,
	} {
		if !uiHasRiskySpans(in) {
			t.Errorf("not detected: %q", in)
		}
		if out := uiRemoveRiskySpans(in, "[removed]"); strings.Contains(out, "hunter2") || strings.Contains(out, "abcdefgh") {
			t.Errorf("not removed from %q: %q", in, out)
		}
		if cleaned := uiRemoveRiskySpans(in, "[removed]"); uiHasRiskySpans(cleaned) {
			t.Errorf("cleaned text refused: %q", cleaned)
		}
	}
}
