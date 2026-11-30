package cully

import (
	"runtime"
	"runtime/debug"
)

// UIVersion is the Cully release the binary was built as; cmd/cully sets it at start. Empty means a build
// that never said ("dev" in the page).
var UIVersion string

// uiBuildInfo describes this binary for the About dialog. It holds no paths, names or tokens.
func uiBuildInfo() map[string]any {
	v := UIVersion
	if v == "" {
		v = "dev"
	}
	out := map[string]any{"version": v, "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				if len(s.Value) > 12 {
					out["commit"] = s.Value[:12]
				} else {
					out["commit"] = s.Value
				}
			case "vcs.time":
				out["built"] = s.Value
			}
		}
	}
	return out
}
