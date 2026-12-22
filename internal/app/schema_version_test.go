package app

import (
	"strings"
	"testing"
)

func TestSchemaVersionError(t *testing.T) {
	for _, tc := range []struct {
		newest, required int
		want             string
	}{{14, 14, ""}, {0, 14, "missing or behind"}, {13, 14, "missing or behind"}, {15, 14, "newer than this binary"}} {
		err := schemaVersionError(tc.newest, tc.required)
		if tc.want == "" {
			if err != nil {
				t.Fatalf("%d/%d: unexpected error %v", tc.newest, tc.required, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%d/%d: got %v, want %q", tc.newest, tc.required, err, tc.want)
		}
	}
}
