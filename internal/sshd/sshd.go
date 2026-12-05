package sshd

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Pinned portable OpenSSH for Windows (PowerShell/Win32-OpenSSH).
// SHA256 is the digest published on the GitHub release asset.
const (
	Win64Version = "10.4.0.0p1-Preview"
	Win64URL     = "https://github.com/PowerShell/Win32-OpenSSH/releases/download/10.4.0.0p1-Preview/OpenSSH-Win64.zip"
	Win64SHA256  = "b67ff8becd203502190ec42ac7787c24c2cd3325ed7700485fe7a1c83d2a7957"

	// RemoteProbeCommand is used by connect and doctor --host. "echo ok" exists
	// on POSIX shells, Windows cmd, and PowerShell. Do not use "true" (missing
	// on cmd) or a bare ssh with no command (that waits for an interactive shell).
	RemoteProbeCommand = "echo ok"
)

type Runner func(name string, args ...string) (out string, err error)

type DownloadFunc func(url, dest string) error

type Env struct {
	GOOS         string
	ProgramFiles string
	ProgramData  string
	IsAdmin      func() bool
	LookPath     func(string) (string, error)
	Run          Runner
	Download     DownloadFunc
	DialTimeout  func(network, addr string, d time.Duration) error
	Stdout       io.Writer
	Stderr       io.Writer
	ConnectWait  time.Duration
	SkipInstall  bool // tests only: don't actually download
}

func (e *Env) out() io.Writer {
	if e.Stdout == nil {
		return io.Discard
	}
	return e.Stdout
}

func (e *Env) errw() io.Writer {
	if e.Stderr == nil {
		return io.Discard
	}
	return e.Stderr
}

func OpenSSHDir(programFiles string) string {
	if programFiles == "" {
		programFiles = `C:\Program Files`
	}
	return filepath.Join(programFiles, "OpenSSH")
}

func VerifySHA256(path, want string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open downloaded zip %s: %w", path, err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fmt.Errorf("hash %s: %w", path, err)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, want) {
		return MismatchError{Path: path, Want: want, Got: got}
	}
	return nil
}

type MismatchError struct {
	Path, Want, Got string
}

func (e MismatchError) Error() string {
	return fmt.Sprintf("OpenSSH zip SHA256 mismatch for %s: want %s, got %s; the file was not extracted or installed", e.Path, e.Want, e.Got)
}

func PortOpen(dial func(network, addr string, d time.Duration) error, addr string, d time.Duration) error {
	if dial == nil {
		dial = func(network, addr string, d time.Duration) error {
			c, err := net.DialTimeout(network, addr, d)
			if err != nil {
				return err
			}
			return c.Close()
		}
	}
	if d == 0 {
		d = 3 * time.Second
	}
	return dial("tcp", addr, d)
}

func POSIXHelp() string {
	return strings.TrimSpace(`
sshd does not appear to be listening on port 22. sshlink will not start or install it (that needs sudo).
Next, on this machine run one of:
  Debian/Ubuntu:  sudo apt-get update && sudo apt-get install -y openssh-server && sudo systemctl enable --now ssh
  Fedora/RHEL:    sudo dnf install -y openssh-server && sudo systemctl enable --now sshd
  macOS:          sudo systemsetup -setremotelogin on
Then re-run sshlink join.
`) + "\n"
}

func WindowsElevationHelp(programFiles string) string {
	dir := OpenSSHDir(programFiles)
	return fmt.Sprintf(`Administrator rights are required to install OpenSSH Server and write C:\\ProgramData\\ssh\\administrators_authorized_keys. sshlink will not auto-elevate or show a UAC prompt.
Next: open an elevated PowerShell and re-run the same sshlink join command. If you prefer to do the server setup by hand:
  1. Download %s
  2. Confirm SHA256 is %s
  3. Extract to %s
  4. powershell -ExecutionPolicy Bypass -File "%s\install-sshd.ps1"
  5. Check the sshd service first. If it is already Running, skip start and do not treat that as an error:
     $s = Get-Service sshd -ErrorAction SilentlyContinue
     if (-not $s) { throw 'sshd service does not exist and is not Running' }
     try { Set-Service sshd -StartupType Automatic -ErrorAction Stop } catch { Write-Warning $_ }
     if ($s.Status -ne 'Running') { Start-Service sshd }
  6. If no firewall rule named sshd exists:
     New-NetFirewallRule -Name sshd -DisplayName "OpenSSH Server (sshd)" -Enabled True -Direction Inbound -Protocol TCP -Action Allow -LocalPort 22
`, Win64URL, Win64SHA256, dir, dir)
}
