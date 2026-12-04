package cully

import "testing"

func TestClassifyRequestKinds(t *testing.T) {
	cases := map[string]string{
		"Fix the mic button, it fails every time":             "debug",
		"the task page is not working after the reload":       "debug",
		"Add a section on the left that groups each prompt":   "feature",
		"please implement SSO for the dashboard":              "feature",
		"What does the gateway do with a 404 from upstream?":  "question",
		"explain how the worker registry decides what to run": "question",
		"Review the migration for safety":                     "review",
		"refactor the ask handler and simplify the prompt":    "refactor",
		"write tests for the goal parser":                     "test",
		"update the README and changelog":                     "docs",
		"deploy 0.4.6 to staging and verify":                  "ops",
		"ok":                                                  "other",
		"continue":                                            "other",
		"":                                                    "other",
		"how do I fix the failing login test?":                "debug",
	}
	for in, want := range cases {
		if got := uiClassifyRequest(in); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
}
