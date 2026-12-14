package cully

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func teamVoiceEnv(t *testing.T, cmd string) {
	t.Helper()
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Setenv("CULLY_TTS_SAY", "")
	t.Setenv("CULLY_TEAM_VOICE", "")
	t.Setenv("CULLY_TTS_CMD", cmd)
}

func teamFakeEngine(t *testing.T, shell string) string {
	t.Helper()
	b, _ := json.Marshal([]string{"sh", "-c", shell})
	return string(b)
}

const teamWavShell = `cat >/dev/null; printf 'RIFF\0\0\0\0WAVEfmt '`

func TestTeamSpeakable(t *testing.T) {
	cases := map[string]string{
		"":                           "",
		"```go\nfmt.Println(1)\n```": "",
		"**Ship it.** See [the docs](https://x.io/a) and https://x.io/b now. Third sentence.": "Ship it. See the docs and now.",
		"## Heading\n- use `grep -r` here\n- done":                                            "Heading use here done",
		"Is it ready? Yes! Then go.":                                                          "Is it ready? Yes!",
	}
	for in, want := range cases {
		if got := teamSpeakable(in); got != want {
			t.Errorf("teamSpeakable(%q) = %q, want %q", in, got, want)
		}
	}
	long := teamSpeakable(strings.Repeat("word ", 200))
	if n := len([]rune(long)); n > teamSpeakChars+1 || !strings.HasSuffix(long, "…") {
		t.Errorf("long reply not capped: %d %q", n, long)
	}
}

func TestTeamSpeakSuccessAndVoiceSubstitution(t *testing.T) {
	teamVoiceEnv(t, teamFakeEngine(t, `cat >/dev/null; printf 'RIFF\0\0\0\0WAVE'; printf '%s' "$0"`))
	st := ttsStatus()
	if !st.Available || st.Engine != "custom" {
		t.Fatalf("status = %+v", st)
	}
	b, _ := json.Marshal([]string{"sh", "-c", `cat >/dev/null; printf 'RIFF\0\0\0\0WAVE'; printf '%s' "$0"`, "{voice}"})
	t.Setenv("CULLY_TTS_CMD", string(b))
	audio, err := speak(context.Background(), "hello there", "bm_george")
	if err != nil || !bytes.HasSuffix(audio, []byte("bm_george")) {
		t.Fatalf("%q %v", audio, err)
	}
	if _, err := speak(context.Background(), "hi", "bad voice; rm -rf"); err == nil {
		t.Fatal("an unsafe voice name was accepted")
	}
}

func TestTeamSpeakUnavailableWithoutEngine(t *testing.T) {
	teamVoiceEnv(t, "")
	st := ttsStatus()
	if st.Available || !strings.Contains(st.Reason, "Voice unavailable") {
		t.Fatalf("status = %+v", st)
	}
	if _, err := speak(context.Background(), "hi", ""); err != errTTSUnavailable {
		t.Fatalf("err = %v", err)
	}
}

func TestTeamSpeakTimeout(t *testing.T) {
	teamVoiceEnv(t, teamFakeEngine(t, "sleep 5"))
	old := teamTTSTimeout
	teamTTSTimeout = 200 * time.Millisecond
	t.Cleanup(func() { teamTTSTimeout = old })
	start := time.Now()
	_, err := speak(context.Background(), "hi", "")
	if err == nil || !strings.Contains(err.Error(), "too long") || time.Since(start) > 3*time.Second {
		t.Fatalf("err = %v after %v", err, time.Since(start))
	}
}

func TestTeamSpeakOversizeAndNotWAV(t *testing.T) {
	teamVoiceEnv(t, teamFakeEngine(t, `cat >/dev/null; printf 'RIFF\0\0\0\0WAVE'; head -c 9000000 /dev/zero`))
	if _, err := speak(context.Background(), "hi", ""); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("err = %v", err)
	}
	t.Setenv("CULLY_TTS_CMD", teamFakeEngine(t, `cat >/dev/null; echo not audio`))
	if _, err := speak(context.Background(), "hi", ""); err == nil || !strings.Contains(err.Error(), "WAV") {
		t.Fatalf("err = %v", err)
	}
	t.Setenv("CULLY_TTS_CMD", teamFakeEngine(t, `exit 3`))
	if _, err := speak(context.Background(), "hi", ""); err == nil {
		t.Fatal("a failing engine succeeded")
	}
}

func TestTeamSpeakHandlers(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	s := &uiServer{m: m}
	teamVoiceEnv(t, "")
	old := teamVoiceLookup
	teamVoiceLookup = func(n string) (Teammate, bool) {
		switch n {
		case "sam":
			return Teammate{Name: "sam", Voice: "af_sky"}, true
		case "quiet":
			return Teammate{Name: "quiet"}, true
		}
		return Teammate{}, false
	}
	t.Cleanup(func() { teamVoiceLookup = old })
	post := func(name, text string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		b, _ := json.Marshal(map[string]string{"teammate": name, "text": text})
		req := httptest.NewRequest("POST", "/api/team/speak", bytes.NewReader(b))
		s.teamSpeakPost(rec, req)
		return rec
	}
	if rec := post("sam", "Hello there."); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Voice unavailable") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	t.Setenv("CULLY_TTS_CMD", teamFakeEngine(t, teamWavShell))
	if rec := post("quiet", "Hello."); rec.Code != 200 {
		t.Fatalf("voice off still speaks on an explicit click: %d %s", rec.Code, rec.Body)
	}
	if rec := post("nobody", "Hello."); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown: %d", rec.Code)
	}
	rec := post("@Sam", "**Hello** there. Second. Third.")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "audio/wav" || !bytes.HasPrefix(rec.Body.Bytes(), []byte("RIFF")) {
		t.Fatalf("%d %s", rec.Code, rec.Header())
	}
	t.Setenv("CULLY_TEAM_VOICE", "1")
	if rec := post("quiet", "Hello."); rec.Code != 200 {
		t.Fatalf("global opt-in: %d", rec.Code)
	}
	g := httptest.NewRecorder()
	s.teamVoiceGet(g, httptest.NewRequest("GET", "/api/team/voice", nil))
	var got struct {
		TTS    ttsState `json:"tts"`
		Global bool     `json:"global"`
	}
	if json.Unmarshal(g.Body.Bytes(), &got) != nil || !got.TTS.Available || !got.Global || !strings.Contains(g.Body.String(), `"stt"`) {
		t.Fatalf("%s", g.Body)
	}
}

func TestTeamSetupTTSUsesOnlyExplicitCommands(t *testing.T) {
	teamVoiceEnv(t, "")
	var calls []string
	old := teamPythonRunner
	teamPythonRunner = func(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if len(args) > 1 && args[0] == "-m" && args[1] == "venv" {
			py := teamTTSPythonBin()
			_ = os.MkdirAll(filepath.Dir(py), 0o700)
			_ = os.WriteFile(py, []byte("x"), 0o700)
		}
		return nil, nil
	}
	t.Cleanup(func() { teamPythonRunner = old })
	if ttsStatus().Available {
		t.Fatal("available before setup")
	}
	var steps []string
	if err := setupTTS(context.Background(), func(s string) { steps = append(steps, s) }); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(calls, "\n")
	if len(calls) != 3 || !strings.Contains(joined, "pip install -q kokoro soundfile") || !strings.Contains(joined, "--warmup") || len(steps) != 3 {
		t.Fatalf("calls = %v", calls)
	}
	if st := ttsStatus(); !st.Available || st.Engine != "kokoro-82m" {
		t.Fatalf("status = %+v", st)
	}
}

func TestTeamSetupTTSFailureLeavesItUnavailable(t *testing.T) {
	teamVoiceEnv(t, "")
	old := teamPythonRunner
	teamPythonRunner = func(context.Context, string, []string, string, ...string) ([]byte, error) {
		return []byte("no network"), os.ErrInvalid
	}
	t.Cleanup(func() { teamPythonRunner = old })
	if err := setupTTS(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "no network") {
		t.Fatalf("err = %v", err)
	}
	if ttsStatus().Available {
		t.Fatal("available after a failed setup")
	}
}

func TestTeamVoiceSetupHandler(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	s := &uiServer{m: m}
	teamVoiceEnv(t, "")
	teamSetupSet(ttsSetupState{State: "none"})
	t.Cleanup(func() { teamSetupSet(ttsSetupState{State: "none"}) })
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	fail := true
	old := teamPythonRunner
	teamPythonRunner = func(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		<-release
		if fail {
			return []byte("noise\nERROR: no network"), os.ErrInvalid
		}
		if len(args) > 1 && args[1] == "venv" {
			py := teamTTSPythonBin()
			_ = os.MkdirAll(filepath.Dir(py), 0o700)
			_ = os.WriteFile(py, []byte("x"), 0o700)
		}
		return nil, nil
	}
	t.Cleanup(func() { teamPythonRunner = old })
	post := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.teamVoiceSetupPost(rec, httptest.NewRequest("POST", "/api/team/voice/setup", nil))
		return rec
	}
	get := func() ttsSetupState {
		rec := httptest.NewRecorder()
		s.teamVoiceGet(rec, httptest.NewRequest("GET", "/api/team/voice", nil))
		var got struct {
			Setup ttsSetupState `json:"tts_setup"`
		}
		if json.Unmarshal(rec.Body.Bytes(), &got) != nil {
			t.Fatalf("%s", rec.Body)
		}
		return got.Setup
	}
	wait := func(state string) ttsSetupState {
		for i := 0; i < 400; i++ {
			if st := get(); st.State == state {
				return st
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("never reached %s: %+v", state, get())
		return ttsSetupState{}
	}
	if get().State != "none" {
		t.Fatalf("initial %+v", get())
	}
	if rec := post(); rec.Code != http.StatusAccepted {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if st := wait("installing"); st.Step == "" {
		t.Fatalf("no step: %+v", st)
	}
	if rec := post(); rec.Code != http.StatusAccepted {
		t.Fatalf("second click: %d", rec.Code)
	}
	close(release)
	st := wait("failed")
	if st.Detail != "ERROR: no network" {
		t.Fatalf("detail = %q", st.Detail)
	}
	mu.Lock()
	if calls != 1 {
		t.Fatalf("runner calls = %d, want 1 (one install at a time)", calls)
	}
	mu.Unlock()
	fail = false
	if rec := post(); rec.Code != http.StatusAccepted {
		t.Fatalf("retry: %d", rec.Code)
	}
	wait("ready")
	if !ttsStatus().Available {
		t.Fatal("not available after setup")
	}
	if rec := post(); rec.Code != http.StatusOK {
		t.Fatalf("already set up: %d", rec.Code)
	}
}
