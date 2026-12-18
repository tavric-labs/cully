package cully

import (
	"os"
	"strings"
	"testing"
)

// A button that sends a message to a running agent must lock itself before the request
// goes out, or a double click delivers the message twice.
func TestSendButtonsLockBeforeTheRequest(t *testing.T) {
	src, err := os.ReadFile("ui_static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(src)
	for _, c := range []struct{ name, marker string }{
		{"review comments", "Please address these review comments on your change:"},
		{"advice apply", "'/advice/' + x.id + '/apply'"},
	} {
		i := strings.Index(js, c.marker)
		if i < 0 {
			t.Fatalf("%s: marker not found", c.name)
		}
		start := i - 400
		if start < 0 {
			start = 0
		}
		before := js[start:i]
		j := strings.Index(js[i:], "await api(")
		if j < 0 {
			t.Fatalf("%s: no api call after marker", c.name)
		}
		between := before + js[i:i+j]
		if !strings.Contains(between, "btn.disabled = true") {
			t.Errorf("%s: handler must disable its button before awaiting the request", c.name)
		}
	}
}
