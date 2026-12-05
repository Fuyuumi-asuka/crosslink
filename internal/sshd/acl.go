package sshd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// RestrictAdminKeysACL runs the documented icacls inheritance reset on
// administrators_authorized_keys. It is a no-op on non-Windows runtimes
// unless Run is provided (tests).
func RestrictAdminKeysACL(e *Env, path string, dryRun bool) error {
	if dryRun {
		fmt.Fprintf(e.out(), "dry-run: would run icacls %s /inheritance:r /grant Administrators:F /grant SYSTEM:F\n", path)
		return nil
	}
	if e.GOOS != "windows" && e.Run == nil {
		return nil
	}
	out, err := run(e, "icacls", path, "/inheritance:r", "/grant", "Administrators:F", "/grant", "SYSTEM:F")
	if err != nil {
		return fmt.Errorf("icacls %s: %w\n%s", path, err, out)
	}
	fmt.Fprintf(e.out(), "set ACL on %s: Administrators and SYSTEM only\n", path)
	return nil
}

func AdminKeysPath(programData string) string {
	if programData == "" {
		programData = `C:\ProgramData`
	}
	return filepath.Join(programData, "ssh", "administrators_authorized_keys")
}

func KeysFileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// InspectACL reports whether path has a tight Windows ACL.
// administrators_authorized_keys must grant Administrators and SYSTEM, and
// must not grant Everyone, Users, or Authenticated Users.
// The dedicated private key must also not be world-readable.
func InspectACL(path, icaclsOutput string) (ok bool, reason string) {
	low := strings.ToLower(icaclsOutput)
	for _, bad := range []string{`everyone:`, `builtin\users:`, `authenticated users:`} {
		if strings.Contains(low, bad) {
			return false, path + " ACL grants access to " + strings.TrimSuffix(bad, ":")
		}
	}
	if strings.Contains(strings.ToLower(filepath.ToSlash(path)), "administrators_authorized_keys") {
		if !strings.Contains(low, `administrators:`) || !strings.Contains(low, `system:`) {
			return false, path + " ACL must grant Administrators and SYSTEM"
		}
	}
	return true, "ACL is restricted"
}

func DefaultReadACL(path string) (ok bool, reason string, err error) {
	cmd := exec.Command("icacls", path)
	out, err := cmd.CombinedOutput()
	text := string(out)
	if err != nil {
		return false, "", fmt.Errorf("icacls %s: %w\n%s", path, err, text)
	}
	ok, reason = InspectACL(path, text)
	return ok, reason, nil
}

func DefaultServiceState(name string) (running bool, reason string, err error) {
	cmd := exec.Command("powershell", "-NoProfile", "-Command",
		fmt.Sprintf("if ($s = Get-Service -Name %s -ErrorAction SilentlyContinue) { $s.Status } else { exit 1 }", name))
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return false, "", fmt.Errorf("sshd service not found: %s", text)
	}
	low := strings.ToLower(text)
	if strings.Contains(low, "running") {
		return true, name + " service is Running", nil
	}
	return false, name + " service is " + text, nil
}
