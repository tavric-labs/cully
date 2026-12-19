package cully

import (
	"strings"
	"testing"
)

// The first-run checklist must mount on the New task page, which has no #fleet element,
// and the palette must not point at pages that do not exist.
func TestOnboardingAndPaletteStatic(t *testing.T) {
	ob, err := uiStaticFS.ReadFile("ui_static/onboarding.js")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ob), "#fleet") {
		t.Fatal("onboarding.js anchors the checklist to #fleet, which the New task page does not render")
	}
	if !strings.Contains(string(ob), `/^#?\/new$/.test(location.hash)) return;`) {
		t.Fatal("onboarding.js must mount the checklist on #/new")
	}
	pal, err := uiStaticFS.ReadFile("ui_static/palette.js")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(pal), "such as Board") {
		t.Fatal("palette.js suggests a Board page that no longer exists")
	}
	if !strings.Contains(string(pal), "groups: ['Go to', 'Insights', 'Sessions']") {
		t.Fatal("the / scope must include the Sessions pages")
	}
}
