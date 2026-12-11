package embed

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Model describes a supported model. Name is what fastembed loads.
type Model struct {
	Name      string
	Alias     string
	Dims      int
	MaxTokens int
	Merge     float64 // starting guesses, not measurements; Calibrate replaces them
	Related   float64
}

// DefaultModel is BAAI/bge-small-en-v1.5: 384 dimensions, 512 tokens. CULLY_EMBED_MODEL selects another.
const DefaultModel = "BAAI/bge-small-en-v1.5"

// Models are the selectable models. The thresholds are starting guesses: nobody has measured them against this
// project's text, and a model with a different score spread (MiniLM scores lower than bge for the same pair)
// needs its own.
var Models = []Model{
	{Name: "BAAI/bge-small-en-v1.5", Alias: "bge-small-en-v1.5", Dims: 384, MaxTokens: 512, Merge: 0.90, Related: 0.78},
	{Name: "sentence-transformers/all-MiniLM-L6-v2", Alias: "all-MiniLM-L6-v2", Dims: 384, MaxTokens: 256, Merge: 0.85, Related: 0.65},
}

// Lookup finds a model by full name or alias, case-insensitively.
func Lookup(name string) (Model, bool) {
	name = strings.TrimSpace(name)
	for _, m := range Models {
		if strings.EqualFold(name, m.Name) || strings.EqualFold(name, m.Alias) {
			return m, true
		}
	}
	return Model{}, false
}

// SelectedModel is the model chosen by CULLY_EMBED_MODEL (default bge-small). ok is false for a name that is not
// supported, in which case the default is returned and the caller should say so.
func SelectedModel(env string) (m Model, ok bool) {
	if strings.TrimSpace(env) == "" {
		m, _ = Lookup(DefaultModel)
		return m, true
	}
	if m, ok = Lookup(env); ok {
		return m, true
	}
	m, _ = Lookup(DefaultModel)
	return m, false
}

// DefaultThresholds are the unmeasured starting guesses for a model, or ok=false for an unknown one.
func DefaultThresholds(model string) (Thresholds, bool) {
	m, ok := Lookup(model)
	if !ok {
		return Thresholds{}, false
	}
	return Thresholds{Model: m.Name, Merge: m.Merge, Related: m.Related}, true
}

type thresholdFile struct {
	Models map[string]Thresholds `json:"models"`
	At     string                `json:"at,omitempty"`
}

// LoadThresholds returns the thresholds for model: the calibrated ones saved at path when they were made for this
// exact model, else the starting guesses. Thresholds saved for another model are never used.
func LoadThresholds(path, model string) (Thresholds, bool) {
	if b, err := os.ReadFile(path); err == nil {
		var f thresholdFile
		if json.Unmarshal(b, &f) == nil {
			if t, ok := f.Models[model]; ok && t.Model == model && t.Valid() {
				return t, true
			}
		}
	}
	return DefaultThresholds(model)
}

// SaveThresholds writes t under its model name, keeping the other models' entries.
func SaveThresholds(path string, t Thresholds) error {
	f := thresholdFile{Models: map[string]Thresholds{}}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &f)
		if f.Models == nil {
			f.Models = map[string]Thresholds{}
		}
	}
	f.Models[t.Model] = t
	f.At = time.Now().UTC().Format(time.RFC3339)
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}
