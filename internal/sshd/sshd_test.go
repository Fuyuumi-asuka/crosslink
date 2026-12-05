package sshd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Fuyuumi-asuka/crosslink/internal/exitcode"
)

func TestVerifySHA256Mismatch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "OpenSSH-Win64.zip")
	if err := os.WriteFile(path, []byte("not-the-official-zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "OpenSSH")
	err := VerifySHA256(path, Win64SHA256)
	if err == nil {
		t.Fatal("expected mismatch")
	}
	var m MismatchError
	if !asMismatch(err, &m) {
		t.Fatalf("want MismatchError, got %T %v", err, err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("must not extract on mismatch")
	}
}

func asMismatch(err error, m *MismatchError) bool {
	e, ok := err.(MismatchError)
	if ok {
		*m = e
	}
	return ok
}

func TestInstallAbortsOnHashMismatchNoExtract(t *testing.T) {
	dir := t.TempDir()
	pf := filepath.Join(dir, "Program Files")
	zipSrc := filepath.Join(dir, "bad.zip")
	if err := os.WriteFile(zipSrc, []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	ran := []string{}
	e := &Env{
		GOOS:         "windows",
		ProgramFiles: pf,
		IsAdmin:      func() bool { return true },
		// Stub port 22 closed so hosts with sshd already listening (including
		// Windows dev machines and CI runners) still exercise the install path.
		DialTimeout: func(network, addr string, d time.Duration) error {
			return errors.New("connection refused")
		},
		Stdout: &stdout,
		Stderr: &stderr,
		Download: func(url, dest string) error {
			b, err := os.ReadFile(zipSrc)
			if err != nil {
				return err
			}
			return os.WriteFile(dest, b, 0o644)
		},
		Run: func(name string, args ...string) (string, error) {
			joined := name + " " + strings.Join(args, " ")
			ran = append(ran, joined)
			if strings.Contains(joined, "Get-Service") {
				return "", errors.New("not installed")
			}
			return "", nil
		},
	}
	err := EnsureServer(e, false)
	if err == nil {
		t.Fatal("expected SHA256 failure")
	}
	if ExitCode(err) != exitcode.Connect {
		t.Fatalf("exit %d (%v)", ExitCode(err), err)
	}
	if _, err := os.Stat(OpenSSHDir(pf)); !os.IsNotExist(err) {
		// directory might be created only after hash ok; make sure install-sshd was not run
		if _, err := os.Stat(filepath.Join(OpenSSHDir(pf), "install-sshd.ps1")); err == nil {
			t.Fatal("extracted/installed after hash mismatch")
		}
	}
	for _, c := range ran {
		if strings.Contains(c, "install-sshd") || strings.Contains(c, "Start-Service") {
			t.Fatalf("must not install after hash mismatch: %s", c)
		}
	}
}

func TestWindowsPathsAndACLCommand(t *testing.T) {
	if OpenSSHDir(`C:\Program Files`) != `C:\Program Files\OpenSSH` &&
		!strings.HasSuffix(filepath.ToSlash(OpenSSHDir(`C:\Program Files`)), "OpenSSH") {
		t.Fatalf("OpenSSHDir %q", OpenSSHDir(`C:\Program Files`))
	}
	p := AdminKeysPath(`C:\ProgramData`)
	if !strings.Contains(filepath.ToSlash(p), "ProgramData") || !strings.Contains(filepath.ToSlash(p), "administrators_authorized_keys") {
		t.Fatalf("admin keys path %q", p)
	}
	dir := t.TempDir()
	keys := filepath.Join(dir, "administrators_authorized_keys")
	if err := os.WriteFile(keys, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var got []string
	var stdout bytes.Buffer
	e := &Env{
		GOOS:   "windows",
		Stdout: &stdout,
		Run: func(name string, args ...string) (string, error) {
			got = append(got, append([]string{name}, args...)...)
			return "ok", nil
		},
	}
	if err := RestrictAdminKeysACL(e, keys, false); err != nil {
		t.Fatal(err)
	}
	want := []string{"icacls", keys, "/inheritance:r", "/grant", "Administrators:F", "/grant", "SYSTEM:F"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("icacls args %q", got)
	}
}

func TestWindowsNoAdminPrintsGuidanceExitHuman(t *testing.T) {
	var stdout, stderr bytes.Buffer
	e := &Env{
		GOOS:         "windows",
		ProgramFiles: `C:\Program Files`,
		IsAdmin:      func() bool { return false },
		// Stub port 22 closed so hosts with sshd already listening still reach
		// the non-admin elevation guidance branch.
		DialTimeout: func(network, addr string, d time.Duration) error {
			return errors.New("connection refused")
		},
		Stdout: &stdout,
		Stderr: &stderr,
	}
	err := EnsureServer(e, false)
	if err == nil {
		t.Fatal("expected need-human")
	}
	if ExitCode(err) != exitcode.NeedHuman {
		t.Fatalf("exit %d", ExitCode(err))
	}
	if !strings.Contains(stderr.String(), "will not auto-elevate") {
		t.Fatalf("guidance: %s", stderr.String())
	}
	if strings.Contains(stderr.String(), "Add-WindowsCapability") {
		t.Fatal("must not recommend Add-WindowsCapability")
	}
}

func TestDryRunWindowsNoDownload(t *testing.T) {
	var stdout bytes.Buffer
	called := false
	e := &Env{
		GOOS:    "windows",
		IsAdmin: func() bool { return true },
		DialTimeout: func(network, addr string, d time.Duration) error {
			return errors.New("connection refused")
		},
		Stdout: &stdout,
		Download: func(url, dest string) error {
			called = true
			return nil
		},
	}
	if err := EnsureServer(e, true); err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("dry-run downloaded")
	}
}

func TestPinnedConstants(t *testing.T) {
	if !strings.Contains(Win64URL, "OpenSSH-Win64.zip") {
		t.Fatalf("url %s", Win64URL)
	}
	if len(Win64SHA256) != 64 {
		t.Fatalf("sha256 length %d", len(Win64SHA256))
	}
}

func TestInspectACL(t *testing.T) {
	admin := `C:\ProgramData\ssh\administrators_authorized_keys`
	ok, reason := InspectACL(admin, admin+` NT AUTHORITY\SYSTEM:(F)\nBUILTIN\\Administrators:(F)\n`)
	if !ok {
		t.Fatalf("tight admin ACL should pass: %s", reason)
	}
	ok, reason = InspectACL(admin, admin+` Everyone:(R)\nBUILTIN\\Users:(R)\n`)
	if ok {
		t.Fatalf("world-readable admin keys should fail, got %s", reason)
	}
	priv := `C:\Users\alice\.ssh\sshlink_ed25519`
	ok, reason = InspectACL(priv, priv+` ALICE\\alice:(F)\nNT AUTHORITY\SYSTEM:(F)\n`)
	if !ok {
		t.Fatalf("user-only key ACL should pass: %s", reason)
	}
	ok, _ = InspectACL(priv, priv+` Everyone:(R)\n`)
	if ok {
		t.Fatal("private key readable by Everyone should fail")
	}
}

func TestPOSIXNoSSHDNeedHuman(t *testing.T) {
	var stdout, stderr bytes.Buffer
	e := &Env{
		GOOS:   "linux",
		Stdout: &stdout,
		Stderr: &stderr,
		DialTimeout: func(network, addr string, d time.Duration) error {
			return errors.New("connection refused")
		},
	}
	if err := EnsureServer(e, true); err != nil {
		t.Fatalf("dry-run should not fail: %v", err)
	}
	err := EnsureServer(e, false)
	if err == nil {
		t.Fatal("expected need-human when sshd is down")
	}
	if ExitCode(err) != exitcode.NeedHuman {
		t.Fatalf("exit %d (%v)", ExitCode(err), err)
	}
	if !strings.Contains(stderr.String(), "sudo") {
		t.Fatalf("guidance: %s", stderr.String())
	}
}

func TestStartServiceSkipsWhenAlreadyRunning(t *testing.T) {
	var stdout, stderr bytes.Buffer
	var cmds []string
	e := &Env{
		GOOS:    "windows",
		IsAdmin: func() bool { return true },
		Stdout:  &stdout,
		Stderr:  &stderr,
		DialTimeout: func(network, addr string, d time.Duration) error {
			return nil
		},
		Run: func(name string, args ...string) (string, error) {
			joined := name + " " + strings.Join(args, " ")
			cmds = append(cmds, joined)
			if strings.Contains(joined, "Get-Service") {
				return "Running", nil
			}
			if strings.Contains(joined, "Start-Service") {
				t.Fatal("Start-Service must be skipped when already Running")
			}
			return "", nil
		},
	}
	if err := EnsureServer(e, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "already Running") {
		t.Fatalf("stdout: %s", stdout.String())
	}
	for _, c := range cmds {
		if strings.Contains(c, "Start-Service") {
			t.Fatalf("started anyway: %s", c)
		}
	}
}

func TestStartServiceSetServiceFailureOnlyWarns(t *testing.T) {
	var stdout, stderr bytes.Buffer
	e := &Env{
		Stdout: &stdout,
		Stderr: &stderr,
		Run: func(name string, args ...string) (string, error) {
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "Get-Service") {
				return "Running", nil
			}
			if strings.Contains(joined, "Set-Service") {
				return "Access denied", errors.New("exit 1")
			}
			if strings.Contains(joined, "Start-Service") {
				t.Fatal("should not Start-Service when already Running")
			}
			return "", nil
		},
	}
	if err := startService(e); err != nil {
		t.Fatalf("Set-Service failure must only warn: %v", err)
	}
	if !strings.Contains(stderr.String(), "warning:") || !strings.Contains(stderr.String(), "Set-Service") {
		t.Fatalf("expected warning, got stderr=%q stdout=%q", stderr.String(), stdout.String())
	}
}

func TestStartServiceFailsWhenMissing(t *testing.T) {
	e := &Env{
		Run: func(name string, args ...string) (string, error) {
			return "", errors.New("exit 1")
		},
	}
	err := startService(e)
	if err == nil {
		t.Fatal("expected failure when service is missing")
	}
	if !strings.Contains(err.Error(), "does not exist and is not Running") {
		t.Fatalf("err: %v", err)
	}
}

func TestStartServiceAlreadyRunningErrorIsOK(t *testing.T) {
	var stdout bytes.Buffer
	gets := 0
	e := &Env{
		Stdout: &stdout,
		Run: func(name string, args ...string) (string, error) {
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "Get-Service") {
				gets++
				if gets == 1 {
					return "Stopped", nil
				}
				return "Running", nil
			}
			if strings.Contains(joined, "Start-Service") {
				return "Cannot start service sshd because it is already running", errors.New("exit 1")
			}
			return "", nil
		},
	}
	if err := startService(e); err != nil {
		t.Fatalf("already-running Start-Service error must not fail: %v", err)
	}
}

func TestWindowsElevationHelpChecksServiceStatus(t *testing.T) {
	h := WindowsElevationHelp(`C:\Program Files`)
	if !strings.Contains(h, "Get-Service sshd") {
		t.Fatalf("help should query service first:\n%s", h)
	}
	if strings.Contains(h, "Set-Service sshd -StartupType Automatic; Start-Service sshd") {
		t.Fatal("help must not unconditionally chain Set-Service and Start-Service")
	}
	if !strings.Contains(h, "does not exist and is not Running") {
		t.Fatalf("help should name the failure case:\n%s", h)
	}
}
