package cully

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func uiPostAudio(s *uiServer, ct string, body []byte) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/voice/transcribe", bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	s.voiceTranscribe(rec, req)
	return rec
}

func TestVoiceIsNotReadyUntilSetUpAndRefusesBadInput(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	t.Setenv("CULLY_STT_CMD", "")
	s := &uiServer{m: m}
	if st := m.voice.status(); st.Ready || st.State != "none" {
		t.Fatalf("status = %+v", st)
	}
	audio := bytes.Repeat([]byte("a"), 500)
	if rec := uiPostAudio(s, "audio/webm;codecs=opus", audio); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not set up") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := uiPostAudio(s, "text/plain", audio); rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("a non-audio type was accepted: %d", rec.Code)
	}
	if err := m.voice.setup("not-a-model"); err == nil {
		t.Fatal("an unknown model was accepted")
	}
}

func TestVoiceTranscribesThroughACustomEngineAndDeletesTheAudio(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	t.Setenv("CULLY_STT_CMD", `["echo","start the nightly build"]`)
	s := &uiServer{m: m}
	if st := m.voice.status(); !st.Ready || st.Engine != "custom" {
		t.Fatalf("status = %+v", st)
	}
	rec := uiPostAudio(s, "audio/webm", bytes.Repeat([]byte("a"), 500))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"text":"start the nightly build"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if left, _ := filepath.Glob(filepath.Join(uiVoiceDir(), "tmp", "clip-*")); len(left) != 0 {
		t.Fatalf("audio was kept: %v", left)
	}
	if rec := uiPostAudio(s, "audio/webm", []byte("tiny")); !strings.Contains(rec.Body.String(), `"text":""`) {
		t.Fatalf("an empty clip: %s", rec.Body)
	}
}

func TestVoiceKeepsOneLoadedWorkerAndReadsItsAnswers(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	t.Setenv("CULLY_STT_CMD", "")
	py := uiVoicePython()
	if err := os.MkdirAll(filepath.Dir(py), 0o700); err != nil {
		t.Fatal(err)
	}
	// A stand-in for the model: one answer per file path on stdin.
	fake := "#!/bin/sh\nn=0\nwhile read f; do n=$((n+1)); if [ -f \"$f\" ]; then echo \"{\\\"text\\\":\\\"clip $n\\\"}\"; else echo '{\"error\":\"x\"}'; fi; done\n"
	if err := os.WriteFile(py, []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uiVoiceDir(), "ready"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.voice.stop)
	for _, want := range []string{"clip 1", "clip 2"} { // the second clip uses the same running worker
		got, err := m.voice.transcribe(bytes.Repeat([]byte("a"), 500), ".webm")
		if err != nil || got != want {
			t.Fatalf("got %q, %v, want %q", got, err, want)
		}
	}
	if st := m.voice.status(); !st.Ready || st.Engine != "faster-whisper" || st.Model != uiVoiceDefaultModel {
		t.Fatalf("status = %+v", st)
	}
}

func TestVoiceRepairsAnInstallWhoseAudioLibraryIsTooNew(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	t.Setenv("CULLY_STT_CMD", "")
	py := uiVoicePython()
	if err := os.MkdirAll(filepath.Dir(py), 0o700); err != nil {
		t.Fatal(err)
	}
	mark := filepath.Join(uiVoiceDir(), "pinned")
	// Until `python -m pip install` has run, the model answers the way faster-whisper does with PyAV 17+.
	fake := "#!/bin/sh\nif [ \"$1\" = \"-m\" ]; then echo \"$@\" > " + mark + "; exit 0; fi\n" +
		"while read f; do if [ -f " + mark + " ]; then echo '{\"text\":\"repaired\"}'; else echo '{\"error\":\"open() got an unexpected keyword argument metadata_errors\"}'; fi; done\n"
	if err := os.WriteFile(py, []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uiVoiceDir(), "ready"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.voice.stop)
	got, err := m.voice.transcribe(bytes.Repeat([]byte("a"), 500), ".webm")
	if err != nil || got != "repaired" {
		t.Fatalf("got %q, %v", got, err)
	}
	if b, _ := os.ReadFile(mark); !strings.Contains(string(b), uiVoiceAVPin) {
		t.Fatalf("pip was run with %q, want the %s pin", b, uiVoiceAVPin)
	}
}

func TestVoiceStatusReportsStepAndModelDownloadProgress(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	t.Setenv("CULLY_STT_CMD", "")

	// Before the model starts downloading, only the step is reported.
	m.voice.setupMu.Lock()
	m.voice.state, m.voice.detail, m.voice.stepNo, m.voice.model = "installing", "Installing faster-whisper", 2, "base.en"
	m.voice.setupMu.Unlock()
	st := m.voice.status()
	if st.State != "installing" || st.Step != 2 || st.Steps != uiVoiceSteps || st.Total != 0 || st.Downloaded != 0 {
		t.Fatalf("step 2 status = %+v", st)
	}

	// During the download, the bytes that have arrived in the model cache are counted against the expected size.
	hf := filepath.Join(uiVoiceDir(), "hf", "hub")
	if err := os.MkdirAll(hf, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hf, "model.bin"), bytes.Repeat([]byte("x"), 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	m.voice.setupMu.Lock()
	m.voice.detail, m.voice.stepNo = "Downloading the base.en speech model", uiVoiceSteps
	m.voice.setupMu.Unlock()
	st = m.voice.status()
	if st.Step != uiVoiceSteps || st.Total != uiVoiceModelBytes["base.en"] || st.Downloaded != 1<<20 {
		t.Fatalf("download status = %+v", st)
	}

	// The count never passes the expected total, so a bar never overflows.
	if err := os.WriteFile(filepath.Join(hf, "big.bin"), bytes.Repeat([]byte("y"), 200<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	if st = m.voice.status(); st.Downloaded != st.Total {
		t.Fatalf("downloaded %d must be capped at total %d", st.Downloaded, st.Total)
	}

	// A failed setup reports no progress, only the reason.
	m.voice.setupMu.Lock()
	m.voice.state, m.voice.detail = "failed", "Installing faster-whisper failed: no network"
	m.voice.setupMu.Unlock()
	if st = m.voice.status(); st.State != "failed" || st.Step != 0 || st.Total != 0 || !strings.Contains(st.Detail, "no network") {
		t.Fatalf("failed status = %+v", st)
	}
}
