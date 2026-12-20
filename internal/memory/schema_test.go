package memory

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

type nullStore struct{}

func (nullStore) Execute(context.Context, string, Request) (Result, error) { return Result{}, nil }

func TestEnumErrorsListAllowedValues(t *testing.T) {
	for field, allowed := range map[string][]string{"entry_type": EntryTypes, "kind": Kinds, "status": Statuses} {
		bad := "nope"
		err := enum(field, &bad, allowed)
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: %v", field, err)
		}
		for _, a := range allowed {
			if !strings.Contains(err.Error(), a) {
				t.Errorf("%s error %q omits %q", field, err, a)
			}
		}
	}
}

func TestNewEntryTypesAreAllowedAndOldOnesKept(t *testing.T) {
	for _, v := range []string{"work", "issue", "learning", "decision", "task", "optimization", "reference", "preference", "gotcha"} {
		if !slices.Contains(EntryTypes, v) {
			t.Errorf("entry type %q missing", v)
		}
	}
	// tasks and optimizations still go through their own tools
	for _, typ := range []string{"task", "optimization"} {
		r := Request{Operation: "log", Log: &LogInput{Summary: "x", Assistant: "claude", EntryType: typ}}
		if err := r.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("log of %s: %v", typ, err)
		}
	}
	r := Request{Operation: "log", Log: &LogInput{Summary: "x", Assistant: "claude", EntryType: "gotcha", Kind: "howto", Status: "open"}}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestCaptureNeedsAKey(t *testing.T) {
	r := Request{Operation: "capture", Capture: &CaptureInput{LogInput: LogInput{Summary: "x", Assistant: "claude"}}}
	if err := r.Validate(); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "key") {
		t.Fatalf("capture without key: %v", err)
	}
	r.Capture.Key = "k"
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if r.Capture.EntryType != "reference" {
		t.Fatalf("capture default entry_type = %q", r.Capture.EntryType)
	}
}

func TestCaptureRejectsCredentialsInNewFields(t *testing.T) {
	r := Request{Operation: "capture", Capture: &CaptureInput{LogInput: LogInput{Key: "k", Summary: "x", Assistant: "claude", Refs: []string{"password=hunter2hunter2"}}}}
	if err := r.Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a credential in refs was accepted: %v", err)
	}
}

func TestSchemaAndCapabilitiesDefault(t *testing.T) {
	s := Service{Store: nullStore{}}
	info := s.Schema(context.Background())
	if !slices.Equal(info.Kinds, Kinds) || info.Capabilities.Backend != "unknown" || info.Capabilities.Semantic != "none" {
		t.Fatalf("schema = %+v", info)
	}
}

func TestTextHashTreatsNilAndEmptyAlike(t *testing.T) {
	empty := ""
	if TextHash("a", nil, nil, nil, nil, nil) != TextHash("a", &empty, &empty, &empty, &empty, &empty) {
		t.Fatal("nil and empty fields hash differently")
	}
	x := "x"
	if TextHash("a", &x, nil, nil, nil, nil) == TextHash("a", nil, &x, nil, nil, nil) {
		t.Fatal("different fields hash the same")
	}
}

func TestLimitTokensCountsMetadata(t *testing.T) {
	r := Result{}
	for i := 0; i < 3; i++ {
		r.Entries = append(r.Entries, Entry{ID: "id", Summary: "s", Key: strings.Repeat("k", 400)})
	}
	r.LimitTokens(150)
	if len(r.Entries) != 1 || !r.Truncated {
		t.Fatalf("metadata ignored: %d entries truncated=%v", len(r.Entries), r.Truncated)
	}
}
