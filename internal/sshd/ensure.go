package sshd

import (
	"archive/zip"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Fuyuumi-asuka/crosslink/internal/exitcode"
)

type NeedHumanError struct {
	Msg string
}

func (e NeedHumanError) Error() string { return e.Msg }

func NeedHuman(msg string) error { return NeedHumanError{Msg: msg} }

type ConnectError struct {
	Msg string
}

func (e ConnectError) Error() string { return e.Msg }

// EnsureServer makes sure this machine can accept SSH, without touching
// passwords, sudoers, or existing user keys.
// On POSIX, if port 22 is down, it prints install/start commands and returns exit 5.
// On Windows, it installs the pinned portable OpenSSH when the caller is admin;
// otherwise it prints elevation instructions and returns exit 5.
func EnsureServer(e *Env, dryRun bool) error {
	if e.GOOS == "windows" {
		return ensureWindows(e, dryRun)
	}
	return ensurePOSIX(e, dryRun)
}

func ensurePOSIX(e *Env, dryRun bool) error {
	if err := PortOpen(e.DialTimeout, "127.0.0.1:22", 2*time.Second); err == nil {
		fmt.Fprintln(e.out(), "sshd is already listening on port 22")
		return nil
	}
	help := POSIXHelp()
	if dryRun {
		fmt.Fprint(e.out(), "dry-run: sshd is not listening; starting it needs sudo, so sshlink will not do it:\n")
		fmt.Fprint(e.out(), help)
		return nil
	}
	// The authorized_keys write already succeeded. sshlink will not run sudo
	// or install packages; print the commands and exit 5 so a person can start sshd.
	fmt.Fprint(e.errw(), help)
	return NeedHuman(strings.TrimSpace(help))
}

func windowsSSHDAvailable(e *Env) bool {
	if err := PortOpen(e.DialTimeout, "127.0.0.1:22", 2*time.Second); err == nil {
		return true
	}
	if e.Run == nil {
		return false
	}
	out, err := run(e, "powershell", "-NoProfile", "-Command",
		"if ($s = Get-Service sshd -ErrorAction SilentlyContinue) { $s.Status } else { exit 1 }")
	if err != nil {
		return false
	}
	low := strings.ToLower(out)
	return strings.Contains(low, "running") || strings.Contains(low, "stopped") || strings.Contains(low, "sshd")
}

func ensureWindows(e *Env, dryRun bool) error {
	if windowsSSHDAvailable(e) {
		if dryRun {
			fmt.Fprintln(e.out(), "dry-run: sshd is already present; would only ensure the service is running (no reinstall)")
			return nil
		}
		fmt.Fprintln(e.out(), "sshd is already present; not reinstalling")
		if e.IsAdmin != nil && e.IsAdmin() {
			if err := startService(e); err != nil {
				return err
			}
		}
		return nil
	}
	admin := e.IsAdmin != nil && e.IsAdmin()
	if !admin {
		help := WindowsElevationHelp(e.ProgramFiles)
		if dryRun {
			fmt.Fprint(e.out(), "dry-run: no Administrator rights; would stop and print this guidance:\n")
			fmt.Fprint(e.out(), help)
			return nil
		}
		fmt.Fprint(e.errw(), help)
		return NeedHuman(strings.TrimSpace(help))
	}
	dir := OpenSSHDir(e.ProgramFiles)
	if dryRun {
		fmt.Fprintf(e.out(), "dry-run: would install pinned OpenSSH %s into %s, start sshd, and add a firewall rule if missing\n", Win64Version, dir)
		return nil
	}
	if err := installPortable(e, dir); err != nil {
		return err
	}
	if err := startService(e); err != nil {
		return err
	}
	if err := ensureFirewall(e); err != nil {
		return err
	}
	return nil
}

func installPortable(e *Env, destDir string) error {
	script := filepath.Join(destDir, "install-sshd.ps1")
	if _, err := os.Stat(script); err == nil {
		fmt.Fprintf(e.out(), "OpenSSH already present at %s\n", destDir)
		return nil
	}
	tmpDir, err := os.MkdirTemp("", "sshlink-openssh-*")
	if err != nil {
		return fmt.Errorf("temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	zipPath := filepath.Join(tmpDir, "OpenSSH-Win64.zip")
	dl := e.Download
	if dl == nil {
		dl = httpDownload
	}
	fmt.Fprintf(e.out(), "downloading %s\n", Win64URL)
	if err := dl(Win64URL, zipPath); err != nil {
		return fmt.Errorf("download OpenSSH-Win64.zip: %w", err)
	}
	if err := VerifySHA256(zipPath, Win64SHA256); err != nil {
		return ConnectError{Msg: err.Error()}
	}
	fmt.Fprintf(e.out(), "SHA256 ok (%s)\n", Win64SHA256)
	if err := unzipTo(zipPath, destDir); err != nil {
		return err
	}
	if _, err := os.Stat(script); err != nil {
		return fmt.Errorf("after extract, missing %s: %w", script, err)
	}
	out, err := run(e, "powershell", "-ExecutionPolicy", "Bypass", "-File", script)
	if err != nil {
		return fmt.Errorf("install-sshd.ps1 failed: %w\n%s", err, out)
	}
	fmt.Fprintf(e.out(), "installed OpenSSH Server into %s\n", destDir)
	return nil
}

func sshdServiceStatus(e *Env) (status string, exists bool, err error) {
	if e.Run == nil {
		return "", false, fmt.Errorf("no command runner configured")
	}
	out, err := run(e, "powershell", "-NoProfile", "-Command",
		"if ($s = Get-Service sshd -ErrorAction SilentlyContinue) { $s.Status } else { exit 1 }")
	if err != nil {
		// Get-Service with no such service exits 1. Treat that as "does not exist".
		return "", false, nil
	}
	return strings.TrimSpace(out), true, nil
}

func setStartupAutomatic(e *Env) {
	out, err := run(e, "powershell", "-NoProfile", "-Command", "Set-Service sshd -StartupType Automatic")
	if err != nil {
		msg := strings.TrimSpace(out)
		if msg != "" {
			fmt.Fprintf(e.errw(), "warning: Set-Service sshd -StartupType Automatic failed: %v\n%s\n", err, msg)
		} else {
			fmt.Fprintf(e.errw(), "warning: Set-Service sshd -StartupType Automatic failed: %v\n", err)
		}
	}
}

func startService(e *Env) error {
	status, exists, err := sshdServiceStatus(e)
	if err != nil {
		return fmt.Errorf("query sshd service: %w", err)
	}
	if !exists {
		return fmt.Errorf("sshd service does not exist and is not Running")
	}
	setStartupAutomatic(e)
	if strings.EqualFold(status, "Running") {
		fmt.Fprintln(e.out(), "sshd service is already Running; start skipped")
		return nil
	}
	out, err := run(e, "powershell", "-NoProfile", "-Command", "Start-Service sshd")
	if err != nil {
		status2, exists2, _ := sshdServiceStatus(e)
		if exists2 && strings.EqualFold(status2, "Running") {
			fmt.Fprintln(e.out(), "sshd service is already Running; start skipped")
			return nil
		}
		if !exists2 {
			return fmt.Errorf("sshd service does not exist and is not Running: %w\n%s", err, out)
		}
		return fmt.Errorf("start sshd service: %w\n%s", err, out)
	}
	fmt.Fprintln(e.out(), "sshd service is Automatic and started")
	return nil
}

func ensureFirewall(e *Env) error {
	// Do not fail the whole install if Get-NetFirewallRule errors; try to add if missing.
	_, err := run(e, "powershell", "-NoProfile", "-Command", "Get-NetFirewallRule -Name sshd -ErrorAction Stop")
	if err == nil {
		fmt.Fprintln(e.out(), "firewall rule sshd already exists")
		return nil
	}
	out, err := run(e, "powershell", "-NoProfile", "-Command",
		`New-NetFirewallRule -Name sshd -DisplayName "OpenSSH Server (sshd)" -Enabled True -Direction Inbound -Protocol TCP -Action Allow -LocalPort 22`)
	if err != nil {
		return fmt.Errorf("create firewall rule sshd: %w\n%s", err, out)
	}
	fmt.Fprintln(e.out(), "added firewall rule sshd for TCP port 22")
	return nil
}

func run(e *Env, name string, args ...string) (string, error) {
	if e.Run == nil {
		return "", fmt.Errorf("no command runner configured for %s", name)
	}
	return e.Run(name, args...)
}

func httpDownload(url, dest string) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, resp.Body)
	return err
}

func unzipTo(zipPath, destDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open zip %s: %w", zipPath, err)
	}
	defer r.Close()
	// The official zip has a top-level OpenSSH-Win64/ directory. Flatten it into destDir.
	prefix := commonTopDir(r.File)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	for _, f := range r.File {
		name := f.Name
		if prefix != "" {
			name = strings.TrimPrefix(name, prefix)
		}
		name = strings.TrimPrefix(name, "/")
		if name == "" || strings.Contains(name, "..") {
			continue
		}
		out := filepath.Join(destDir, filepath.FromSlash(name))
		if !strings.HasPrefix(out, destDir) {
			continue
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(out, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		w, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(w, rc)
		w.Close()
		rc.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

func commonTopDir(files []*zip.File) string {
	var top string
	for _, f := range files {
		n := strings.ReplaceAll(f.Name, "\\", "/")
		i := strings.IndexByte(n, '/')
		if i <= 0 {
			return ""
		}
		cand := n[:i+1]
		if top == "" {
			top = cand
		} else if cand != top {
			return ""
		}
	}
	return top
}

func ExitCode(err error) int {
	if err == nil {
		return exitcode.OK
	}
	switch err.(type) {
	case NeedHumanError:
		return exitcode.NeedHuman
	case ConnectError, MismatchError:
		return exitcode.Connect
	default:
		return exitcode.Config
	}
}
