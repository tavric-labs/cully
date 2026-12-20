package cully

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const cursorSandboxMarker = "# Managed by Cully: Cursor sandbox AppArmor profile"

type cursorSandboxState struct {
	NeedsProfile bool   `json:"needsProfile"`
	Detail       string `json:"detail"`
}

func cursorSandboxHelper() (string, error) {
	bin, err := exec.LookPath("cursor-agent")
	if err != nil {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			return "", homeErr
		}
		bin = filepath.Join(home, ".local", "bin", "cursor-agent")
	}
	bin, err = filepath.EvalSymlinks(bin)
	if err != nil {
		return "", fmt.Errorf("find Cursor CLI: %w", err)
	}
	for _, name := range []string{"cursorsandbox", "cursor-sandbox"} {
		p := filepath.Join(filepath.Dir(bin), name)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
			return filepath.EvalSymlinks(p)
		}
	}
	return "", fmt.Errorf("Cursor's sandbox helper was not found beside %s; update Cursor first", bin)
}

func cursorSandboxSystemPath(uid int) string {
	return fmt.Sprintf("/etc/apparmor.d/cully-cursor-sandbox-%d", uid)
}

// A profile file is evidence of installation, not proof that the running kernel
// loaded it. The actual Cursor launch remains the sandbox availability check.
func inspectCursorSandbox(goos, helper string, uid int, readFile func(string) ([]byte, error)) *cursorSandboxState {
	if goos != "linux" {
		return nil
	}
	b, err := readFile("/proc/sys/kernel/apparmor_restrict_unprivileged_userns")
	if err != nil || strings.TrimSpace(string(b)) != "1" {
		return nil
	}
	want, err := cursorSandboxProfile(helper, uid)
	if err != nil {
		return nil
	}
	installed, err := readFile(cursorSandboxSystemPath(uid))
	if err == nil && string(installed) == want {
		return &cursorSandboxState{Detail: "The Cursor AppArmor profile is installed. A Cursor task still needs to verify that the kernel has loaded it."}
	}
	return &cursorSandboxState{NeedsProfile: true, Detail: "AppArmor restricts user namespaces on this host. If Cursor cannot start its sandbox, run cully setup --cursor-sandbox to prepare a profile for its actual install path. Loading it requires an administrator; a user-local install alone cannot change kernel policy."}
}

func cursorSandboxCheck() *cursorSandboxState {
	if runtime.GOOS != "linux" {
		return nil
	}
	helper, err := cursorSandboxHelper()
	if err != nil {
		return nil
	}
	return inspectCursorSandbox(runtime.GOOS, helper, os.Getuid(), os.ReadFile)
}

// Match only this user's current helper. Cursor updates that move the helper
// require regenerating and reloading the profile. No global sysctl is changed.
func cursorSandboxProfile(helper string, uid int) (string, error) {
	if !filepath.IsAbs(helper) || strings.ContainsAny(helper, "\x00\n\r\t*?[]{}") || uid < 0 {
		return "", fmt.Errorf("cannot create an AppArmor profile for an unsafe helper path")
	}
	p := strconv.Quote(helper)
	return fmt.Sprintf(`%s
# Allow only the Cursor helper to create the namespaces its sandbox needs.
# Cursor continues to apply its own filesystem and syscall restrictions.
abi <abi/4.0>,
include <tunables/global>

profile cully_cursor_sandbox_%d %s flags=(attach_disconnected) {
  file,
  /** ix,
  capability sys_admin,
  capability net_admin,
  capability chown,
  capability setuid,
  capability setgid,
  capability setpcap,
  network unix,
  network inet stream,
  network inet6 stream,
  network inet dgram,
  network inet6 dgram,
  network netlink raw,
  signal (receive) peer=unconfined,
  userns,
  mount,
  remount,
  umount,
  %s mr,
}
`, cursorSandboxMarker, uid, p, p), nil
}

func stageCursorSandboxProfile(home, helper string, uid int) (string, error) {
	profile, err := cursorSandboxProfile(helper, uid)
	if err != nil {
		return "", err
	}
	p := filepath.Join(home, ".local", "share", "cully", "apparmor", fmt.Sprintf("cursor-sandbox-%d", uid))
	if st, err := os.Lstat(p); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%s is a symbolic link; Cully will not write through it", p)
	}
	wrote, err := writeOwnedFile(p, cursorSandboxMarker, profile)
	if err != nil {
		return "", err
	}
	if !wrote {
		return "", fmt.Errorf("preserved user-owned profile at %s; move it aside before preparing a managed profile", p)
	}
	return p, nil
}

// SetupCursorSandbox stages a user-local profile, without invoking sudo,
// changing kernel settings, loading policy or changing agent configuration.
func SetupCursorSandbox(w io.Writer) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("Cursor AppArmor setup applies to Linux only")
	}
	helper, err := cursorSandboxHelper()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	p, err := stageCursorSandboxProfile(home, helper, os.Getuid())
	if err != nil {
		return err
	}
	target := cursorSandboxSystemPath(os.Getuid())
	fmt.Fprintf(w, "Prepared user-local AppArmor profile: %s\nCursor helper: %s\n", p, helper)
	fmt.Fprintln(w, "This is not installed in the kernel yet. An administrator must review and run:")
	fmt.Fprintf(w, "  apparmor_parser --skip-kernel-load --skip-cache %s\n", quote(p))
	fmt.Fprintf(w, "  sudo install -m 0644 --backup=numbered -- %s %s\n", quote(p), quote(target))
	fmt.Fprintf(w, "  sudo apparmor_parser --replace %s\n", quote(target))
	fmt.Fprintln(w, "Requires AppArmor 4 and its parser. Global user-namespace restrictions stay unchanged. Start a new Cursor task after loading the profile; regenerate it after a Cursor update moves the helper.")
	return nil
}

func cursorSandboxFailureHint(message string) string {
	if isCursorSandboxFailure(message) {
		return message + "\nCursor edit tasks cannot run on this host while its sandbox is unavailable. Cully kept Cursor's sandbox enabled. On Linux, run cully setup --cursor-sandbox to prepare a profile for the installed helper, then ask an administrator to load it. A user-local install cannot load AppArmor policy."
	}
	return message
}

func isCursorSandboxFailure(message string) bool {
	return strings.Contains(message, "Sandbox mode is enabled but not available") || strings.Contains(message, "Sandbox failed to start")
}

// removeStagedCursorSandboxProfile deletes the user-local profile Cully staged, if it is still Cully's. The
// system copy under /etc/apparmor.d needs an administrator, so uninstall only reports it.
func removeStagedCursorSandboxProfile(w io.Writer, home string, uid int) error {
	p := filepath.Join(home, ".local", "share", "cully", "apparmor", fmt.Sprintf("cursor-sandbox-%d", uid))
	if st, err := os.Lstat(p); err != nil || st.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	if err := removeOwnedFile(p, cursorSandboxMarker); err != nil {
		return err
	}
	if sys := cursorSandboxSystemPath(uid); fileExists(sys) {
		fmt.Fprintf(w, "The loaded AppArmor profile %s was left in place. An administrator can unload and remove it with: sudo apparmor_parser --remove %s && sudo rm %s\n", sys, sys, sys)
	}
	return nil
}
