package cully

import (
	"context"
	"fmt"
	"io"
)

// RunTeam runs `cully team ...` for the CLI entry point.
func RunTeam(in io.Reader, out io.Writer, args []string) error {
	return runTeamCommand(args, in, out)
}

func init() {
	teamVoiceLookup = func(name string) (Teammate, bool) {
		team, err := loadTeam()
		if err != nil {
			return Teammate{}, false
		}
		for _, t := range team {
			if t.Name == name {
				return t, true
			}
		}
		return Teammate{}, false
	}
}

// RunVoice runs `cully voice status|setup [--stt] [--tts]`. Setup downloads
// models, so it only happens when the user runs it explicitly.
func RunVoice(out io.Writer, args []string) error {
	usage := fmt.Errorf("usage: cully voice status | setup [--stt] [--tts]")
	if len(args) == 0 {
		return usage
	}
	v := &uiVoice{}
	switch args[0] {
	case "status":
		st := v.status()
		fmt.Fprintf(out, "speech to text: ready=%v\n", st.Ready)
		tts := ttsStatus()
		fmt.Fprintf(out, "text to speech: available=%v engine=%s %s\n", tts.Available, tts.Engine, tts.Reason)
		return nil
	case "setup":
		stt, tts := false, false
		for _, a := range args[1:] {
			switch a {
			case "--stt":
				stt = true
			case "--tts":
				tts = true
			default:
				return usage
			}
		}
		if !stt && !tts {
			stt, tts = true, true
		}
		if stt {
			fmt.Fprintf(out, "Setting up speech to text (%s) in %s\n", uiVoiceModel(), uiVoiceDir())
			if err := v.install(uiVoiceModel()); err != nil {
				return fmt.Errorf("speech to text: %w", err)
			}
		}
		if tts {
			fmt.Fprintln(out, "Setting up text to speech (Kokoro-82M, Apache-2.0)")
			if err := setupTTS(context.Background(), func(s string) { fmt.Fprintln(out, " -", s) }); err != nil {
				return fmt.Errorf("text to speech: %w", err)
			}
		}
		fmt.Fprintln(out, "Ready. Restart `cully ui`.")
		return nil
	}
	return usage
}
