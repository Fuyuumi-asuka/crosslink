package transport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// SSH talks to a remote machine using the system ssh binary (and sftp for
// Windows remote paths). POSIX remotes use quoted ssh commands. Windows
// paths (C:/... or C:\...) go through sftp so the drive colon is never
// parsed as scp's host:path separator. Every invocation uses BatchMode=yes
// and ConnectTimeout from Timeout. Private keys and passwords are never read
// or passed; authentication is whatever ~/.ssh/config already provides.
type SSH struct {
	Host    string
	Timeout int // seconds; default 15
}

// NewSSH returns an SSH transport. timeoutSec <= 0 defaults to 15.
func NewSSH(host string, timeoutSec int) *SSH {
	if timeoutSec <= 0 {
		timeoutSec = 15
	}
	return &SSH{Host: host, Timeout: timeoutSec}
}

func (s *SSH) deadline() time.Duration {
	// A little longer than ConnectTimeout so we still stop if DNS hangs.
	return time.Duration(s.Timeout+2) * time.Second
}

func (s *SSH) sshPrefix() []string {
	return []string{
		"-o", "BatchMode=yes",
		"-o", fmt.Sprintf("ConnectTimeout=%d", s.Timeout),
	}
}

// quoteRemote wraps a remote path for a POSIX-like remote shell.
func quoteRemote(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'"'"'`) + "'"
}

// writeRemoteCommand is the remote shell command used by Write.
// Using ssh+cat (instead of scp host:path) means the path is quoted the
// same way as Read/Remove, so spaces and special characters are safe.
func writeRemoteCommand(path string) string {
	return "cat > " + quoteRemote(path)
}

func classifySSHError(err error, stderr string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: connection timed out", ErrUnreachable)
	}
	msg := strings.ToLower(stderr + " " + err.Error())
	for _, needle := range []string{
		"connection refused",
		"connection timed out",
		"connecttimeout",
		"timed out",
		"could not resolve",
		"name or service not known",
		"no route to host",
		"permission denied",
		"host key verification failed",
		"connection reset",
		"network is unreachable",
		"no such host",
		"operation timed out",
		"connection closed",
		"ssh: could not",
		"not accessible",
		"unable to connect",
		"unknown host",
		"temporary failure in name resolution",
		"no address associated",
		"i/o timeout",
		"signal: killed",
	} {
		if strings.Contains(msg, needle) {
			out := strings.TrimSpace(stderr)
			if out == "" {
				out = err.Error()
			}
			return fmt.Errorf("%w: %s", ErrUnreachable, out)
		}
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 255 {
		out := strings.TrimSpace(stderr)
		if out == "" {
			out = err.Error()
		}
		return fmt.Errorf("%w: %s", ErrUnreachable, out)
	}
	return err
}

func lookSSH() error {
	if _, err := exec.LookPath("ssh"); err != nil {
		return fmt.Errorf("%w: ssh is not installed or not on PATH; install OpenSSH and retry", ErrUnreachable)
	}
	return nil
}

type sshResult struct {
	stdout   []byte
	stderr   string
	exitCode int
	err      error
}

func (s *SSH) runSSH(remoteCmd string) sshResult {
	if err := lookSSH(); err != nil {
		return sshResult{err: err, exitCode: -1}
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.deadline())
	defer cancel()
	args := append(s.sshPrefix(), s.Host, remoteCmd)
	cmd := exec.CommandContext(ctx, "ssh", args...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	res := sshResult{stdout: out.Bytes(), stderr: errb.String(), err: err}
	if ctx.Err() == context.DeadlineExceeded {
		res.err = fmt.Errorf("%w: connection timed out after %s", ErrUnreachable, s.deadline())
		res.exitCode = -1
		return res
	}
	if err != nil {
		if c := classifySSHError(err, res.stderr); errors.Is(c, ErrUnreachable) {
			res.err = c
			res.exitCode = -1
			return res
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			res.exitCode = ee.ExitCode()
		} else {
			res.exitCode = -1
		}
		return res
	}
	res.exitCode = 0
	return res
}

func unreachableErr(path, step string, err error) error {
	return &Error{
		Path:  path,
		Step:  step,
		Err:   err,
		Hint:  "check the SSH alias, network, and that BatchMode keys work; no files were written",
		Fatal: true,
	}
}

// Read implements Transport using `ssh host cat -- path` on POSIX remotes,
// or sftp get on Windows remotes.
func (s *SSH) Read(path string) ([]byte, error) {
	if isWindowsPath(path) {
		return s.readWindows(path)
	}
	res := s.runSSH("cat -- " + quoteRemote(path))
	if res.err != nil {
		if errors.Is(res.err, ErrUnreachable) {
			return nil, unreachableErr(path, "read", res.err)
		}
		low := strings.ToLower(res.stderr)
		if strings.Contains(low, "no such file") || strings.Contains(low, "not found") || strings.Contains(low, "cannot find") {
			return nil, &Error{Path: path, Step: "read", Err: ErrNotFound, Hint: "check the remote path in .mdsync.toml"}
		}
		return nil, &Error{Path: path, Step: "read", Err: fmt.Errorf("%s", strings.TrimSpace(res.stderr+" "+res.err.Error())), Hint: "check the remote path and retry"}
	}
	return res.stdout, nil
}

// Exists implements Transport using `ssh host test -e` on POSIX remotes,
// or sftp get on Windows remotes.
func (s *SSH) Exists(path string) (bool, error) {
	if isWindowsPath(path) {
		return s.existsWindows(path)
	}
	res := s.runSSH("test -e " + quoteRemote(path) + " -a ! -d " + quoteRemote(path))
	if res.err != nil {
		if errors.Is(res.err, ErrUnreachable) {
			return false, unreachableErr(path, "exists", res.err)
		}
		if res.exitCode == 1 {
			return false, nil
		}
		return false, &Error{Path: path, Step: "exists", Err: fmt.Errorf("%s", strings.TrimSpace(res.stderr+" "+res.err.Error())), Hint: "check the remote path and retry"}
	}
	return true, nil
}

// ParentExists implements Transport.
func (s *SSH) ParentExists(path string) (bool, error) {
	if isWindowsPath(path) {
		return s.parentExistsWindows(path)
	}
	parent := ParentOf(path)
	if parent == "" || parent == "." {
		return true, nil
	}
	res := s.runSSH("test -d " + quoteRemote(parent))
	if res.err != nil {
		if errors.Is(res.err, ErrUnreachable) {
			return false, unreachableErr(path, "parent-exists", res.err)
		}
		if res.exitCode == 1 {
			return false, nil
		}
		return false, &Error{Path: path, Step: "parent-exists", Err: fmt.Errorf("%s", strings.TrimSpace(res.stderr+" "+res.err.Error())), Hint: "check the remote parent path; mdsync will not create it"}
	}
	return true, nil
}

// Write implements Transport using `ssh host 'cat > path'` with the file
// on stdin. This avoids scp's unquoted host:path concatenation, which
// breaks when the remote path contains spaces or special characters.
func (s *SSH) Write(path string, data []byte) error {
	if err := lookSSH(); err != nil {
		return unreachableErr(path, "write", err)
	}
	ok, err := s.ParentExists(path)
	if err != nil {
		return err
	}
	if !ok {
		return &Error{Path: path, Step: "write", Err: ErrParentMissing, Hint: "create the remote parent directory yourself, then retry; mdsync will not mkdir"}
	}
	if isWindowsPath(path) {
		return s.writeWindows(path, data)
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.deadline())
	defer cancel()
	args := append(s.sshPrefix(), s.Host, writeRemoteCommand(path))
	cmd := exec.CommandContext(ctx, "ssh", args...)
	cmd.Stdin = bytes.NewReader(data)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return unreachableErr(path, "write", fmt.Errorf("%w: connection timed out", ErrUnreachable))
		}
		if c := classifySSHError(err, errb.String()); errors.Is(c, ErrUnreachable) {
			return unreachableErr(path, "write", c)
		}
		return &Error{Path: path, Step: "write", Err: fmt.Errorf("%s", strings.TrimSpace(errb.String()+" "+err.Error())), Hint: "check the remote path, permissions, and that the parent directory exists"}
	}
	return nil
}

// Remove implements Transport.
func (s *SSH) Remove(path string) error {
	if isWindowsPath(path) {
		return s.removeWindows(path)
	}
	res := s.runSSH("rm -f -- " + quoteRemote(path))
	if res.err != nil {
		if errors.Is(res.err, ErrUnreachable) {
			return unreachableErr(path, "remove", res.err)
		}
		return &Error{Path: path, Step: "remove", Err: fmt.Errorf("%s", strings.TrimSpace(res.stderr+" "+res.err.Error())), Hint: "check remote permissions and retry"}
	}
	return nil
}

// ListBackups implements Transport by listing the parent directory.
func (s *SSH) ListBackups(filePath string) ([]string, error) {
	if isWindowsPath(filePath) {
		return s.listBackupsWindows(filePath)
	}
	parent := ParentOf(filePath)
	res := s.runSSH("ls -1 " + quoteRemote(parent))
	if res.err != nil {
		if errors.Is(res.err, ErrUnreachable) {
			return nil, unreachableErr(filePath, "list-backups", res.err)
		}
		low := strings.ToLower(res.stderr + " " + res.err.Error())
		if strings.Contains(low, "no such file") || strings.Contains(low, "not found") {
			return nil, nil
		}
		return nil, &Error{Path: filePath, Step: "list-backups", Err: fmt.Errorf("%s", strings.TrimSpace(res.stderr+" "+res.err.Error())), Hint: "check the remote directory"}
	}
	var out []string
	for _, line := range strings.Split(string(res.stdout), "\n") {
		name := strings.TrimSpace(strings.TrimRight(line, "\r"))
		if name == "" {
			continue
		}
		candidate := joinRemote(filePath, name)
		if IsBackupName(filePath, candidate) {
			out = append(out, candidate)
		}
	}
	SortBackupsNewestFirst(out)
	return out, nil
}

func joinRemote(livePath, backupBase string) string {
	parent := ParentOf(livePath)
	sep := "/"
	if strings.Contains(livePath, `\`) && !strings.Contains(livePath, "/") {
		sep = `\`
	}
	if strings.HasSuffix(parent, "/") || strings.HasSuffix(parent, `\`) {
		return parent + backupBase
	}
	return parent + sep + backupBase
}
