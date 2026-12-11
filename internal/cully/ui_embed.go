package cully

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mcp-runtime/cully/internal/embed"
)

// Local semantic similarity. In Local mode Cully can compare two texts by meaning, so the proposal gate and
// memory capture notice a duplicate worded differently. The model (BAAI/bge-small-en-v1.5 by default; set
// CULLY_EMBED_MODEL=all-MiniLM-L6-v2 for the smaller one) runs through fastembed in Cully's own private Python
// environment, set up once, with one long-lived worker that stops after ten idle minutes: the same pattern as
// voice input, and no native Go dependency. Without the setup every caller falls back to the word-overlap check
// and says so. In MCP mode Mem0 owns embeddings and nothing here runs.

//go:embed ui_embed_worker.py
var uiEmbedScript string

const (
	uiEmbedIdle       = 10 * time.Minute
	uiEmbedTimeout    = 2 * time.Minute
	uiEmbedSetupLimit = 30 * time.Minute
	uiEmbedCacheMax   = 4000
	uiEmbedBatch      = 64
)

func uiEmbedDir() string { return filepath.Join(cullyDir(), "embed") }

func uiEmbedPython() string { return filepath.Join(uiEmbedDir(), "venv", "bin", "python") }

func uiEmbedThresholdsPath() string { return filepath.Join(uiEmbedDir(), "thresholds.json") }

// uiEmbedSelected is the model CULLY_EMBED_MODEL names (default bge-small), and whether the name was known.
func uiEmbedSelected() (embed.Model, bool) {
	return embed.SelectedModel(os.Getenv("CULLY_EMBED_MODEL"))
}

type uiEmbed struct {
	mu      sync.Mutex // one request at a time to the worker
	setupMu sync.Mutex
	state   string // "", installing or failed
	detail  string
	worker  *exec.Cmd
	in      io.WriteCloser
	out     *bufio.Reader
	timer   *time.Timer
	cacheMu sync.Mutex
	cache   map[string][]float32
	// override replaces the worker in tests.
	override embed.Embedder
}

type uiEmbedStatus struct {
	Ready      bool              `json:"ready"`
	Mode       string            `json:"mode"`   // local or mcp
	Method     string            `json:"method"` // semantic or lexical: what the duplicate checks use now
	Model      string            `json:"model"`
	Dims       int               `json:"dims,omitempty"`
	State      string            `json:"state"` // none, installing, ready or failed
	Detail     string            `json:"detail,omitempty"`
	Note       string            `json:"note,omitempty"`
	Thresholds *embed.Thresholds `json:"thresholds,omitempty"`
	Index      any               `json:"index,omitempty"` // what the memory index holds (model, dims, vectors)
}

func (e *uiEmbed) ready() bool {
	if e.override != nil {
		return true
	}
	m, _ := uiEmbedSelected()
	b, err := os.ReadFile(filepath.Join(uiEmbedDir(), "ready"))
	if err != nil || strings.TrimSpace(string(b)) != m.Name {
		return false
	}
	_, err = os.Stat(uiEmbedPython())
	return err == nil
}

// embedder is the ready model, or nil.
func (e *uiEmbed) embedder() embed.Embedder {
	if !e.ready() {
		return nil
	}
	return e
}

func (e *uiEmbed) Model() string {
	if e.override != nil {
		return e.override.Model()
	}
	m, _ := uiEmbedSelected()
	return m.Name
}

func (e *uiEmbed) Dims() int {
	if e.override != nil {
		return e.override.Dims()
	}
	m, _ := uiEmbedSelected()
	return m.Dims
}

// Embed returns unit vectors for texts, from the cache where it can and from the worker for the rest.
func (e *uiEmbed) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if !e.ready() {
		return nil, embed.ErrUnavailable
	}
	model := e.Model()
	out := make([][]float32, len(texts))
	var need []string
	var at []int
	e.cacheMu.Lock()
	for i, t := range texts {
		if v, ok := e.cache[model+"\x00"+t]; ok {
			out[i] = v
		} else {
			need, at = append(need, t), append(at, i)
		}
	}
	e.cacheMu.Unlock()
	for lo := 0; lo < len(need); lo += uiEmbedBatch {
		hi := lo + uiEmbedBatch
		if hi > len(need) {
			hi = len(need)
		}
		vs, err := e.raw(ctx, need[lo:hi])
		if err != nil {
			return nil, err
		}
		e.cacheMu.Lock()
		if e.cache == nil || len(e.cache) > uiEmbedCacheMax {
			e.cache = map[string][]float32{}
		}
		for j, v := range vs {
			out[at[lo+j]] = v
			e.cache[model+"\x00"+need[lo+j]] = v
		}
		e.cacheMu.Unlock()
	}
	return out, nil
}

func (e *uiEmbed) raw(ctx context.Context, texts []string) ([][]float32, error) {
	if e.override != nil {
		return e.override.Embed(ctx, texts)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	vs, err := e.viaWorker(ctx, texts)
	if err != nil {
		return nil, err
	}
	for _, v := range vs {
		if len(v) != e.Dims() {
			e.kill()
			return nil, errors.New("the embedding model returned vectors of an unexpected size")
		}
		embed.Normalize(v)
	}
	return vs, nil
}

func (e *uiEmbed) viaWorker(ctx context.Context, texts []string) ([][]float32, error) {
	if e.worker == nil {
		script := filepath.Join(uiEmbedDir(), "embed.py")
		if err := os.WriteFile(script, []byte(uiEmbedScript), 0o600); err != nil {
			return nil, err
		}
		cmd := exec.Command(uiEmbedPython(), script)
		cmd.Env = e.env()
		in, err := cmd.StdinPipe()
		if err != nil {
			return nil, err
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, errors.New("could not start the embedding model")
		}
		e.worker, e.in, e.out = cmd, in, bufio.NewReader(out)
	}
	if e.timer != nil {
		e.timer.Stop()
	}
	defer func() {
		if e.worker != nil {
			e.timer = time.AfterFunc(uiEmbedIdle, e.stop)
		}
	}()
	req, _ := json.Marshal(map[string]any{"texts": texts})
	if _, err := e.in.Write(append(req, '\n')); err != nil {
		e.kill()
		return nil, errors.New("the embedding model stopped; try again")
	}
	type reply struct {
		line []byte
		err  error
	}
	ch := make(chan reply, 1)
	go func(r *bufio.Reader) { l, err := r.ReadBytes('\n'); ch <- reply{l, err} }(e.out)
	select {
	case r := <-ch:
		if r.err != nil {
			e.kill()
			return nil, errors.New("the embedding model stopped; try again")
		}
		var a struct {
			Vectors [][]float32 `json:"vectors"`
			Error   string      `json:"error"`
		}
		if json.Unmarshal(bytes.TrimSpace(r.line), &a) != nil {
			e.kill()
			return nil, errors.New("the embedding model gave an unreadable answer")
		}
		if a.Error != "" {
			return nil, errors.New("the embedding model failed (" + uiClip(a.Error, 120) + ")")
		}
		if len(a.Vectors) != len(texts) {
			return nil, errors.New("the embedding model returned the wrong number of vectors")
		}
		return a.Vectors, nil
	case <-ctx.Done():
		e.kill()
		return nil, ctx.Err()
	case <-time.After(uiEmbedTimeout):
		e.kill()
		return nil, errors.New("embedding took too long")
	}
}

func (e *uiEmbed) env() []string {
	m, _ := uiEmbedSelected()
	return append(os.Environ(), "CULLY_EMBED_MODEL_NAME="+m.Name, "CULLY_EMBED_CACHE="+filepath.Join(uiEmbedDir(), "models"), "PIP_DISABLE_PIP_VERSION_CHECK=1")
}

func (e *uiEmbed) kill() {
	if e.worker != nil {
		_ = e.in.Close()
		_ = e.worker.Process.Kill()
		_, _ = e.worker.Process.Wait()
		e.worker, e.in, e.out = nil, nil, nil
	}
}

// stop shuts the worker down, freeing its memory. The next request starts it again.
func (e *uiEmbed) stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.kill()
}

// setup installs fastembed in a private virtual environment and downloads the selected model. It runs fixed
// commands; only the model name varies, and only from the supported list.
func (e *uiEmbed) setup() error {
	m, _ := uiEmbedSelected()
	e.setupMu.Lock()
	if e.state == "installing" {
		e.setupMu.Unlock()
		return errors.New("setup is already running")
	}
	e.state, e.detail = "installing", "Starting"
	e.setupMu.Unlock()
	go func() {
		err := e.install(m)
		e.setupMu.Lock()
		defer e.setupMu.Unlock()
		if err != nil {
			e.state, e.detail = "failed", err.Error()
			return
		}
		e.state, e.detail = "", ""
	}()
	return nil
}

// install is the blocking setup, also used by `cully embed setup`.
func (e *uiEmbed) install(m embed.Model) error {
	dir := uiEmbedDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), uiEmbedSetupLimit)
	defer cancel()
	run := func(what, name string, args ...string) error {
		e.setupMu.Lock()
		e.detail = what
		e.setupMu.Unlock()
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = dir
		cmd.Env = e.env()
		if out, err := cmd.CombinedOutput(); err != nil {
			tail := strings.TrimSpace(string(out))
			if len(tail) > 300 {
				tail = tail[len(tail)-300:]
			}
			return errors.New(what + " failed: " + tail)
		}
		return nil
	}
	if _, err := os.Stat(uiEmbedPython()); err != nil {
		if err := run("Creating the Python environment", "python3", "-m", "venv", filepath.Join(dir, "venv")); err != nil {
			return err
		}
	}
	if err := run("Installing fastembed", uiEmbedPython(), "-m", "pip", "install", "-q", "fastembed"); err != nil {
		return err
	}
	script := filepath.Join(dir, "embed.py")
	if err := os.WriteFile(script, []byte(uiEmbedScript), 0o600); err != nil {
		return err
	}
	if err := run("Downloading the "+m.Name+" model", uiEmbedPython(), script, "--warmup"); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "ready"), []byte(m.Name), 0o600)
}

func (e *uiEmbed) status() uiEmbedStatus {
	m, known := uiEmbedSelected()
	st := uiEmbedStatus{Model: m.Name, Dims: m.Dims, Mode: "local", State: "none", Method: "lexical"}
	if embeddedMemory() == nil {
		st.Mode = "mcp"
		st.Note = "MCP mode: the memory server (Mem0) owns embeddings, so Cully does not embed here and the duplicate checks use word overlap."
		return st
	}
	if th, ok := embed.LoadThresholds(uiEmbedThresholdsPath(), m.Name); ok {
		st.Thresholds = &th
	}
	if a := embeddedAPI().Admin; a != nil {
		if vs, err := a.VectorState(context.Background()); err == nil {
			st.Index = vs
		}
	}
	if e.ready() {
		st.Ready, st.State, st.Method = true, "ready", "semantic"
		if !known {
			st.Note = "CULLY_EMBED_MODEL names an unknown model; using " + m.Name + "."
		}
		return st
	}
	e.setupMu.Lock()
	defer e.setupMu.Unlock()
	if e.state != "" {
		st.State, st.Detail = e.state, e.detail
	}
	st.Note = "The embedding model is not set up for " + m.Name + ", so duplicate checks use word overlap. Run `cully embed setup`."
	if !known {
		st.Note += " CULLY_EMBED_MODEL names an unknown model; the default is used."
	}
	return st
}

// uiSemantic is a ready model with the thresholds chosen for it: what a duplicate check needs.
type uiSemantic struct {
	Matcher embed.Matcher
	Th      embed.Thresholds
}

// semantic returns the semantic check, or nil and the reason there is none (said wherever the check runs).
func (e *uiEmbed) semantic() (*uiSemantic, string) {
	if embeddedMemory() == nil {
		return nil, "MCP mode: Mem0 owns embeddings, so this check is by wording only"
	}
	emb := e.embedder()
	if emb == nil {
		return nil, "the embedding model is not set up, so this check is by wording only (run cully embed setup)"
	}
	th, ok := embed.LoadThresholds(uiEmbedThresholdsPath(), emb.Model())
	if !ok {
		return nil, "no thresholds for model " + emb.Model() + ", so this check is by wording only"
	}
	return &uiSemantic{Matcher: embed.Matcher{E: emb}, Th: th}, ""
}

func (s *uiServer) embedGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.embed.status())
}

func (s *uiServer) embedSetup(w http.ResponseWriter, r *http.Request) {
	if embeddedMemory() == nil {
		uiError(w, http.StatusBadRequest, "MCP mode: Mem0 owns embeddings; there is nothing to set up here")
		return
	}
	if err := s.m.embed.setup(); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusAccepted, s.m.embed.status())
}
