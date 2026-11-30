package cully

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // zone names work on a machine with no zoneinfo folder
)

// The page's own time zone. Daily figures are split at the user's midnight, not the server's. The page
// sends it as X-Cully-TZ (or ?tz=): an IANA name such as "America/Los_Angeles", which follows daylight
// saving across the whole period, or minutes east of UTC such as "-420", a fixed offset. Without it, or
// when it is not understood, the caller's default stays.

const uiMaxZoneMinutes = 14 * 60

func uiParseZone(v string) *time.Location {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 64 {
		return nil
	}
	if n, err := strconv.Atoi(v); err == nil {
		if n < -uiMaxZoneMinutes || n > uiMaxZoneMinutes {
			return nil
		}
		return time.FixedZone("UTC"+v, n*60)
	}
	if loc, err := time.LoadLocation(v); err == nil && v != "Local" {
		return loc
	}
	return nil
}

func uiRequestZone(r *http.Request, def *time.Location) *time.Location {
	v := r.Header.Get("X-Cully-TZ")
	if v == "" {
		v = r.URL.Query().Get("tz")
	}
	if loc := uiParseZone(v); loc != nil {
		return loc
	}
	return def
}
