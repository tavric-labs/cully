package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

var nativeUIStackOS = runtime.GOOS

func runNativeUIStack(action, unit string) error {
	if nativeUIStackOS != "linux" {
		return fmt.Errorf("--host-server needs a Linux host with systemd user services (this is %s); use the Docker stack without --host-server", nativeUIStackOS)
	}
	if strings.ContainsAny(unit, "/\\ \t\n") || strings.HasPrefix(unit, "-") || !strings.HasSuffix(unit, ".service") {
		return errors.New("--host-unit needs a systemd user service name ending in .service")
	}
	switch action {
	case "up":
		return runNativeUICommand("systemctl", "--user", "--no-pager", "start", unit)
	case "reload-server", "reload-ui":
		return runNativeUICommand("systemctl", "--user", "--no-pager", "restart", unit)
	case "status":
		return runNativeUICommand("systemctl", "--user", "--no-pager", "status", unit)
	case "stop":
		return runNativeUICommand("systemctl", "--user", "--no-pager", "stop", unit)
	case "logs":
		return runNativeUICommand("journalctl", "--user", "--unit", unit, "--lines", "100", "--no-pager")
	case "code":
		return printNativeUICode()
	default:
		return fmt.Errorf("unknown UI stack action %q", action)
	}
}

func runNativeUICommand(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("native Cully UI: %w", err)
	}
	return nil
}

func printNativeUICode() error {
	dir := os.Getenv("CULLY_STATE_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(home, ".local", "state", "cully-ui")
	}
	code, err := os.ReadFile(filepath.Join(dir, "ui-token"))
	if err != nil {
		return fmt.Errorf("read the native UI access code (set CULLY_STATE_DIR to match the unit): %w", err)
	}
	_, err = fmt.Fprintln(os.Stdout, strings.TrimSpace(string(code)))
	return err
}
