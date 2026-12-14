package cully

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Team voice. Spoken replies are off by default and opt-in per teammate
// (Teammate.Voice) or globally. Speech is made on this machine by an open-source
// engine: Kokoro-82M (Apache-2.0), installed only when the user runs
// `cully voice setup --tts`, in Cully's own folder under cullyDir()/voice, or any
// engine named by CULLY_TTS_CMD. Text never goes to an external speech service.
// macOS `say` is an optional fallback, used only when CULLY_TTS_SAY=1; it is
// part of macOS and is not open source, and is labelled that way.
//
// CULLY_TTS_CMD is a JSON list of words (like CULLY_STT_CMD). The reply text is
// written to its stdin, "{voice}" in any word is replaced by the teammate's
// voice name, and it writes a WAV file to stdout.

const (
	teamTTSSetupLimit = 45 * time.Minute
	teamTTSMaxAudio   = 8 << 20
	teamSpeakChars    = 240
	teamSpeakSentence = 2
	teamTTSDefault    = "af_heart" // Kokoro's default voice
)

var teamTTSTimeout = 60 * time.Second

var (
	errTTSUnavailable = errors.New("voice unavailable")
	teamVoiceName     = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,40}$`)
)

// teamVoiceLookup finds a saved teammate by name. The team store sets it; until
// then no teammate is found.
var teamVoiceLookup = func(name string) (Teammate, bool) { return Teammate{}, false }

type ttsState struct {
	Available bool   `json:"available"`
	Engine    string `json:"engine,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

func teamTTSCustom() []string {
	var cmd []string
	if raw := strings.TrimSpace(os.Getenv("CULLY_TTS_CMD")); raw != "" && json.Unmarshal([]byte(raw), &cmd) == nil && len(cmd) > 0 {
		return cmd
	}
	return nil
}

func teamTTSReadyFile() string { return filepath.Join(uiVoiceDir(), "tts_ready") }

// Kokoro's dependencies do not build on the newest Python, so it gets its own
// environment built with a supported interpreter instead of the speech-to-text one.
func teamTTSPythonBin() string { return filepath.Join(uiVoiceDir(), "tts-venv", "bin", "python") }

func teamTTSInterpreter() string {
	for _, name := range []string{"python3.12", "python3.11", "python3.10", "python3"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return "python3"
}

func teamTTSScript() string { return filepath.Join(uiVoiceDir(), "tts.py") }

func teamSayEnabled() bool {
	if os.Getenv("CULLY_TTS_SAY") != "1" || runtime.GOOS != "darwin" {
		return false
	}
	_, err := exec.LookPath("say")
	return err == nil
}

// ttsStatus says which speech engine will be used, or why none can be.
func ttsStatus() ttsState {
	if teamTTSCustom() != nil {
		return ttsState{Available: true, Engine: "custom"}
	}
	if _, err := os.Stat(teamTTSReadyFile()); err == nil {
		if _, err := os.Stat(teamTTSPythonBin()); err == nil {
			return ttsState{Available: true, Engine: "kokoro-82m"}
		}
	}
	if teamSayEnabled() {
		return ttsState{Available: true, Engine: "macos-say (not open source)"}
	}
	return ttsState{Reason: "Voice unavailable: no local speech engine is set up. Run `cully voice setup --tts` to install Kokoro-82M (Apache-2.0) on this machine, or set CULLY_TTS_CMD."}
}

var teamSpeakMu sync.Mutex // one voice at a time on the machine

// speak turns text into WAV audio with the local engine. voice may be empty.
func speak(ctx context.Context, text, voice string) ([]byte, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("nothing to say")
	}
	if voice != "" && !teamVoiceName.MatchString(voice) {
		return nil, errors.New("invalid voice name")
	}
	st := ttsStatus()
	if !st.Available {
		return nil, errTTSUnavailable
	}
	teamSpeakMu.Lock()
	defer teamSpeakMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, teamTTSTimeout)
	defer cancel()

	var cmd *exec.Cmd
	var tmp string
	switch st.Engine {
	case "custom":
		words := teamTTSCustom()
		args := make([]string, len(words))
		for i, a := range words {
			args[i] = strings.ReplaceAll(a, "{voice}", voice)
		}
		cmd = exec.CommandContext(ctx, args[0], args[1:]...)
	case "kokoro-82m":
		v := voice
		if v == "" {
			v = teamTTSDefault
		}
		if err := os.WriteFile(teamTTSScript(), []byte(teamTTSPython), 0o600); err != nil {
			return nil, err
		}
		cmd = exec.CommandContext(ctx, teamTTSPythonBin(), teamTTSScript(), v)
		// the model is fetched at setup only, never while speaking
		cmd.Env = append(os.Environ(), "HF_HOME="+filepath.Join(uiVoiceDir(), "hf"), "HF_HUB_OFFLINE=1")
	default: // macos-say
		dir := filepath.Join(uiVoiceDir(), "tmp")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		f, err := os.CreateTemp(dir, "say-*.wav")
		if err != nil {
			return nil, err
		}
		tmp = f.Name()
		_ = f.Close()
		defer os.Remove(tmp)
		args := []string{"-o", tmp, "--data-format=LEI16@22050"}
		if voice != "" {
			args = append(args, "-v", voice)
		}
		cmd = exec.CommandContext(ctx, "say", args...)
	}
	cmd.Stdin = strings.NewReader(text)
	// Kill the whole process group on timeout: an engine wrapper such as sh -c
	// leaves its child holding the output pipe, which would keep Run waiting.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	out := &teamCapBuf{max: teamTTSMaxAudio}
	cmd.Stdout = out
	cmd.Stderr = nil
	if err := cmd.Run(); err != nil {
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			return nil, errors.New("speech took too long")
		case out.over:
			return nil, errors.New("speech audio was too large")
		}
		return nil, errors.New("the speech engine failed")
	}
	if out.over {
		return nil, errors.New("speech audio was too large")
	}
	audio := out.b.Bytes()
	if tmp != "" {
		b, err := os.ReadFile(tmp)
		if err != nil {
			return nil, errors.New("the speech engine failed")
		}
		audio = b
	}
	if len(audio) > teamTTSMaxAudio {
		return nil, errors.New("speech audio was too large")
	}
	if len(audio) < 12 || string(audio[:4]) != "RIFF" || string(audio[8:12]) != "WAVE" {
		return nil, errors.New("the speech engine did not produce a WAV file")
	}
	return audio, nil
}

// teamCapBuf collects output and fails the write once max is passed, which
// makes exec stop copying and the process get a closed pipe.
type teamCapBuf struct {
	b    bytes.Buffer
	max  int
	over bool
}

func (c *teamCapBuf) Write(p []byte) (int, error) {
	if c.b.Len()+len(p) > c.max {
		c.over = true
		return 0, errors.New("too large")
	}
	return c.b.Write(p)
}

var (
	teamReFence  = regexp.MustCompile("(?s)```.*?(```|$)")
	teamReInline = regexp.MustCompile("`[^`]*`")
	teamReImage  = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	teamReLink   = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	teamReURL    = regexp.MustCompile(`(?i)\b(?:https?://|www\.)\S+`)
	teamReLead   = regexp.MustCompile(`(?m)^\s*(?:#{1,6}\s+|>\s*|[-*+]\s+|\d+[.)]\s+)`)
	teamReMark   = regexp.MustCompile(`[*_~|#>]+`)
	teamReSpace  = regexp.MustCompile(`\s+`)
	teamReSent   = regexp.MustCompile(`[.!?]+(?:["')\]]*)\s+`)
)

// teamSpeakable reduces a reply to what is worth saying aloud: markdown, code
// and links removed, at most two sentences and 240 characters. The full reply
// stays in the panel.
func teamSpeakable(text string) string {
	text = teamReFence.ReplaceAllString(text, " ")
	text = teamReImage.ReplaceAllString(text, " ")
	text = teamReLink.ReplaceAllString(text, "$1")
	text = teamReURL.ReplaceAllString(text, " ")
	text = teamReInline.ReplaceAllString(text, " ")
	text = teamReLead.ReplaceAllString(text, "")
	text = teamReMark.ReplaceAllString(text, "")
	text = strings.TrimSpace(teamReSpace.ReplaceAllString(text, " "))
	if text == "" {
		return ""
	}
	out, rest := "", text
	for n := 0; n < teamSpeakSentence && rest != ""; n++ {
		loc := teamReSent.FindStringIndex(rest)
		var s string
		if loc == nil {
			s, rest = rest, ""
		} else {
			s, rest = rest[:loc[1]], rest[loc[1]:]
		}
		out = strings.TrimSpace(out + " " + strings.TrimSpace(s))
	}
	if r := []rune(out); len(r) > teamSpeakChars {
		cut := string(r[:teamSpeakChars])
		if i := strings.LastIndexByte(cut, ' '); i > teamSpeakChars/2 {
			cut = cut[:i]
		}
		out = strings.TrimRight(cut, " ,;:-") + "…"
	}
	return out
}

// teamVoiceGlobal is true when every teammate may speak (opt-in, off by default).
func teamVoiceGlobal() bool {
	if os.Getenv("CULLY_TEAM_VOICE") == "1" {
		return true
	}
	_, err := os.Stat(filepath.Join(uiVoiceDir(), "team_voice_on"))
	return err == nil
}

// teamPythonRunner runs one setup command; tests replace it.
var teamPythonRunner = func(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	return cmd.CombinedOutput()
}

// setupTTS installs Kokoro-82M into Cully's voice folder. It runs only when the
// user explicitly asks (`cully voice setup --tts`); nothing calls it on its own.
// progress, if set, is told each step.
func setupTTS(ctx context.Context, progress func(string)) error {
	if progress == nil {
		progress = func(string) {}
	}
	dir := uiVoiceDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, teamTTSSetupLimit)
	defer cancel()
	env := []string{"HF_HOME=" + filepath.Join(dir, "hf"), "PIP_DISABLE_PIP_VERSION_CHECK=1"}
	run := func(what, name string, args ...string) error {
		progress(what)
		if out, err := teamPythonRunner(ctx, dir, env, name, args...); err != nil {
			tail := strings.TrimSpace(string(out))
			if len(tail) > 300 {
				tail = tail[len(tail)-300:]
			}
			return errors.New(what + " failed: " + tail)
		}
		return nil
	}
	if _, err := os.Stat(teamTTSPythonBin()); err != nil {
		if err := run("Creating the Python environment", teamTTSInterpreter(), "-m", "venv", filepath.Join(dir, "tts-venv")); err != nil {
			return err
		}
	}
	if err := run("Installing Kokoro-82M", teamTTSPythonBin(), "-m", "pip", "install", "-q", "kokoro", "soundfile"); err != nil {
		return err
	}
	if err := os.WriteFile(teamTTSScript(), []byte(teamTTSPython), 0o600); err != nil {
		return err
	}
	if err := run("Downloading the Kokoro-82M voice model", teamTTSPythonBin(), teamTTSScript(), "--warmup"); err != nil {
		return err
	}
	return os.WriteFile(teamTTSReadyFile(), []byte("1"), 0o600)
}

// teamTTSPython reads text on stdin and writes a WAV to stdout. With --warmup
// it only loads the model (this is the one step that downloads it).
const teamTTSPython = `import sys, io
import numpy as np
import soundfile as sf
from kokoro import KPipeline

warm = len(sys.argv) > 1 and sys.argv[1] == "--warmup"
voice = "af_heart" if warm or len(sys.argv) < 2 else sys.argv[1]
pipe = KPipeline(lang_code="a", repo_id="hexgrad/Kokoro-82M")
text = "Ready." if warm else sys.stdin.read()
parts = [np.asarray(a) for _, _, a in pipe(text, voice=voice) if a is not None]
if warm:
    sys.exit(0)
if not parts:
    sys.exit(1)
buf = io.BytesIO()
sf.write(buf, np.concatenate(parts), 24000, format="WAV", subtype="PCM_16")
sys.stdout.buffer.write(buf.getvalue())
`

// registerTeamVoice adds the team voice routes.
func (s *uiServer) registerTeamVoice(mux *http.ServeMux) {
	mux.Handle("GET /api/team/voice", s.api(s.teamVoiceGet))
	mux.Handle("POST /api/team/speak", s.api(s.teamSpeakPost))
	mux.Handle("POST /api/team/voice/setup", s.api(s.teamVoiceSetupPost))
}

// ttsSetupState is the progress of a browser-started install.
type ttsSetupState struct {
	State  string `json:"state"` // none, installing, ready, failed
	Step   string `json:"step,omitempty"`
	Detail string `json:"detail,omitempty"`
}

var (
	teamSetupMu  sync.Mutex
	teamSetupCur = ttsSetupState{State: "none"}
)

func teamSetupGet() ttsSetupState {
	teamSetupMu.Lock()
	defer teamSetupMu.Unlock()
	return teamSetupCur
}

func teamSetupSet(st ttsSetupState) {
	teamSetupMu.Lock()
	teamSetupCur = st
	teamSetupMu.Unlock()
}

// teamSetupDetail reduces an install error to its last short line, with
// configured tokens removed.
func teamSetupDetail(err error, redact func(string) string) string {
	lines := strings.Split(strings.TrimSpace(err.Error()), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if redact != nil {
		last = redact(last)
	}
	if r := []rune(last); len(r) > 160 {
		last = string(r[len(r)-160:])
	}
	if last == "" {
		last = "setup failed"
	}
	return last
}

// teamVoiceSetupPost starts the text-to-speech install on an explicit click. It
// answers 202 at once; progress is read from GET /api/team/voice.
func (s *uiServer) teamVoiceSetupPost(w http.ResponseWriter, r *http.Request) {
	teamSetupMu.Lock()
	if teamSetupCur.State == "installing" {
		cur := teamSetupCur
		teamSetupMu.Unlock()
		uiJSON(w, http.StatusAccepted, cur)
		return
	}
	if ttsStatus().Available {
		teamSetupMu.Unlock()
		uiJSON(w, http.StatusOK, ttsSetupState{State: "ready"})
		return
	}
	teamSetupCur = ttsSetupState{State: "installing", Step: "Starting"}
	cur := teamSetupCur
	teamSetupMu.Unlock()
	redact := s.m.cfg.Tokens.redact
	go func() {
		err := setupTTS(context.Background(), func(step string) {
			teamSetupSet(ttsSetupState{State: "installing", Step: step})
		})
		if err != nil {
			teamSetupSet(ttsSetupState{State: "failed", Detail: teamSetupDetail(err, redact)})
			return
		}
		teamSetupSet(ttsSetupState{State: "ready"})
	}()
	uiJSON(w, http.StatusAccepted, cur)
}

func (s *uiServer) teamVoiceGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, map[string]any{
		"tts":       ttsStatus(),
		"tts_setup": teamSetupGet(),
		"stt":       s.m.voice.status(),
		"global":    teamVoiceGlobal(),
	})
}

func teamVoiceFail(w http.ResponseWriter, code int, reason string) {
	uiJSON(w, code, map[string]string{"error": reason, "reason": reason})
}

func (s *uiServer) teamSpeakPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Teammate string `json:"teammate"`
		Text     string `json:"text"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(body.Teammate), "@"))
	tm, ok := teamVoiceLookup(name)
	if !ok {
		uiError(w, http.StatusNotFound, "unknown teammate")
		return
	}
	// A click is an explicit request, so it works for any teammate. The
	// teammate's voice setting only decides whether new replies are read aloud
	// automatically.
	if st := ttsStatus(); !st.Available {
		teamVoiceFail(w, http.StatusServiceUnavailable, st.Reason)
		return
	}
	text := teamSpeakable(s.m.cfg.Tokens.redact(body.Text))
	if text == "" {
		uiError(w, http.StatusBadRequest, "nothing to say")
		return
	}
	audio, err := speak(r.Context(), text, tm.Voice)
	if err != nil {
		if errors.Is(err, errTTSUnavailable) {
			teamVoiceFail(w, http.StatusServiceUnavailable, ttsStatus().Reason)
			return
		}
		uiError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(audio)
}
