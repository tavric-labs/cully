package cully

import (
	"strings"
	"testing"
)

func TestBackgroundPageErrorHasRetryAndRecovers(t *testing.T) {
	b, err := uiStaticFS.ReadFile("ui_static/background.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	for _, want := range []string{"role: 'alert'", "'Try again'", "failed || sig !== memo.sig"} {
		if !strings.Contains(js, want) {
			t.Errorf("background.js missing %q", want)
		}
	}
	l, err := uiStaticFS.ReadFile("ui_static/ledger.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(l), "'aria-label': 'Roll back: '") {
		t.Error("ledger Roll back buttons need a distinguishing aria-label")
	}
}
