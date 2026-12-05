package transport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// isWindowsPath reports whether path is a Windows drive or UNC path,
// such as C:/Users/me/notes/MEMORY.md or C:\Users\me\notes\MEMORY.md.
func isWindowsPath(path string) bool {
	if strings.HasPrefix(path, `\`) && strings.HasPrefix(path[1:], `\`) {
		return len(path) > 2
	}
	if len(path) < 3 {
		return false
	}
	c := path[0]
	if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
		if path[1] == ':' && (path[2] == '/' || path[2] == '\\') {
			return true
		}
	}
	return false
}

// sftpQuote wraps a path for an OpenSSH sftp batch command.
// Windows drive paths get a leading slash so Windows OpenSSH does not treat
// them as relative to the home directory: C:/Users/me/file.md becomes
// "/C:/Users/me/file.md". Backslashes are normalized to slashes.
func sftpQuote(path string) string {
	return `"` + strings.ReplaceAll(sftpRemotePath(path), `"`, `\"`) + `"`
}

// sftpRemotePath rewrites a Windows drive path for sftp. POSIX paths are unchanged.
func sftpRemotePath(path string) string {
	p := path
	if strings.HasPrefix(p, "/") && isWindowsPath(strings.TrimPrefix(p, "/")) {
		p = strings.TrimPrefix(p, "/")
	}
	if !isWindowsPath(p) {
		return path
	}
	p = strings.ReplaceAll(p, `\`, "/")
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p
}

func sftpGetBatch(remote, local string) string {
	return "get " + sftpQuote(remote) + " " + sftpQuote(local) + "\n"
}

func sftpPutBatch(local, remote string) string {
	return "put " + sftpQuote(local) + " " + sftpQuote(remote) + "\n"
}

func sftpLsBatch(path string) string {
	return "ls " + sftpQuote(path) + "\n"
}

func sftpRmBatch(path string) string {
	return "rm " + sftpQuote(path) + "\n"
}

func sftpNotFound(stderr, stdout string) bool {
	msg := strings.ToLower(stderr + " " + stdout)
	for _, n := range []string{
		"no such file",
		"not found",
		"cannot find",
		"does not exist",
		"failed to open",
		"couldn't open",
		"could not open",
		"no such",
	} {
		if strings.Contains(msg, n) {
			return true
		}
	}
	return false
}

func lookSFTP() error {
	if err := lookSSH(); err != nil {
		return err
	}
	if _, err := exec.LookPath("sftp"); err != nil {
		return fmt.Errorf("%w: sftp is not installed or not on PATH; install OpenSSH and retry (needed for Windows remote paths)", ErrUnreachable)
	}
	return nil
}

func (s *SSH) runSFTP(batch string) sshResult {
	if err := lookSFTP(); err != nil {
		return sshResult{err: err, exitCode: -1}
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.deadline())
	defer cancel()
	args := append(s.sshPrefix(), "-q", "-b", "-", s.Host)
	cmd := exec.CommandContext(ctx, "sftp", args...)
	cmd.Stdin = strings.NewReader(batch)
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
		if c := classifySSHError(err, res.stderr+" "+string(res.stdout)); errors.Is(c, ErrUnreachable) {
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

func (s *SSH) readWindows(path string) ([]byte, error) {
	tmp, err := os.CreateTemp("", "mdsync-sftp-")
	if err != nil {
		return nil, &Error{Path: path, Step: "read", Err: err, Hint: "cannot create a temporary file for sftp"}
	}
	local := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(local)
	res := s.runSFTP(sftpGetBatch(path, local))
	if res.err != nil {
		if errors.Is(res.err, ErrUnreachable) {
			return nil, unreachableErr(path, "read", res.err)
		}
		if sftpNotFound(res.stderr, string(res.stdout)) {
			return nil, &Error{Path: path, Step: "read", Err: ErrNotFound, Hint: "check the remote path in .mdsync.toml"}
		}
		return nil, &Error{Path: path, Step: "read", Err: fmt.Errorf("%s", strings.TrimSpace(res.stderr+" "+string(res.stdout)+" "+res.err.Error())), Hint: "check the remote path and retry"}
	}
	data, err := os.ReadFile(local)
	if err != nil {
		return nil, &Error{Path: path, Step: "read", Err: err, Hint: "sftp reported success but the temporary file could not be read"}
	}
	return data, nil
}

func (s *SSH) writeWindows(path string, data []byte) error {
	ok, err := s.ParentExists(path)
	if err != nil {
		return err
	}
	if !ok {
		return &Error{Path: path, Step: "write", Err: ErrParentMissing, Hint: "create the remote parent directory yourself, then retry; mdsync will not mkdir"}
	}
	tmp, err := os.CreateTemp("", "mdsync-sftp-")
	if err != nil {
		return &Error{Path: path, Step: "write", Err: err, Hint: "cannot create a temporary file for sftp"}
	}
	local := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(local)
	if err := os.WriteFile(local, data, 0o600); err != nil {
		return &Error{Path: path, Step: "write", Err: err, Hint: "cannot write a temporary file for sftp"}
	}
	res := s.runSFTP(sftpPutBatch(local, path))
	if res.err != nil {
		if errors.Is(res.err, ErrUnreachable) {
			return unreachableErr(path, "write", res.err)
		}
		return &Error{Path: path, Step: "write", Err: fmt.Errorf("%s", strings.TrimSpace(res.stderr+" "+string(res.stdout)+" "+res.err.Error())), Hint: "check the remote path, permissions, and that the parent directory exists"}
	}
	return nil
}

func (s *SSH) existsWindows(path string) (bool, error) {
	tmp, err := os.CreateTemp("", "mdsync-sftp-")
	if err != nil {
		return false, &Error{Path: path, Step: "exists", Err: err, Hint: "cannot create a temporary file for sftp"}
	}
	local := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(local)
	res := s.runSFTP(sftpGetBatch(path, local))
	if res.err != nil {
		if errors.Is(res.err, ErrUnreachable) {
			return false, unreachableErr(path, "exists", res.err)
		}
		if sftpNotFound(res.stderr, string(res.stdout)) || strings.Contains(strings.ToLower(res.stderr+" "+string(res.stdout)), "is a directory") {
			return false, nil
		}
		return false, &Error{Path: path, Step: "exists", Err: fmt.Errorf("%s", strings.TrimSpace(res.stderr+" "+string(res.stdout)+" "+res.err.Error())), Hint: "check the remote path and retry"}
	}
	return true, nil
}

func (s *SSH) parentExistsWindows(path string) (bool, error) {
	parent := ParentOf(path)
	if parent == "" || parent == "." {
		return true, nil
	}
	res := s.runSFTP(sftpLsBatch(parent))
	if res.err != nil {
		if errors.Is(res.err, ErrUnreachable) {
			return false, unreachableErr(path, "parent-exists", res.err)
		}
		if sftpNotFound(res.stderr, string(res.stdout)) || res.exitCode != 0 {
			return false, nil
		}
		return false, &Error{Path: path, Step: "parent-exists", Err: fmt.Errorf("%s", strings.TrimSpace(res.stderr+" "+string(res.stdout)+" "+res.err.Error())), Hint: "check the remote parent path; mdsync will not create it"}
	}
	return true, nil
}

func (s *SSH) removeWindows(path string) error {
	res := s.runSFTP(sftpRmBatch(path))
	if res.err != nil {
		if errors.Is(res.err, ErrUnreachable) {
			return unreachableErr(path, "remove", res.err)
		}
		if sftpNotFound(res.stderr, string(res.stdout)) {
			return nil
		}
		return &Error{Path: path, Step: "remove", Err: fmt.Errorf("%s", strings.TrimSpace(res.stderr+" "+string(res.stdout)+" "+res.err.Error())), Hint: "check remote permissions and retry"}
	}
	return nil
}

func (s *SSH) listBackupsWindows(filePath string) ([]string, error) {
	parent := ParentOf(filePath)
	res := s.runSFTP(sftpLsBatch(parent))
	if res.err != nil {
		if errors.Is(res.err, ErrUnreachable) {
			return nil, unreachableErr(filePath, "list-backups", res.err)
		}
		if sftpNotFound(res.stderr, string(res.stdout)) {
			return nil, nil
		}
		return nil, &Error{Path: filePath, Step: "list-backups", Err: fmt.Errorf("%s", strings.TrimSpace(res.stderr+" "+string(res.stdout)+" "+res.err.Error())), Hint: "check the remote directory"}
	}
	var out []string
	for _, name := range parseSftpList(string(res.stdout)) {
		candidate := joinRemote(filePath, name)
		if IsBackupName(filePath, candidate) {
			out = append(out, candidate)
		}
	}
	SortBackupsNewestFirst(out)
	return out, nil
}

// parseSftpList returns basenames from an sftp ls listing.
func parseSftpList(listing string) []string {
	var out []string
	for _, line := range strings.Split(listing, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		if line == "" || strings.HasPrefix(line, "sftp>") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		name := fields[len(fields)-1]
		name = strings.Trim(name, `"`)
		if i := strings.LastIndexAny(name, `/\`); i >= 0 {
			name = name[i+1:]
		}
		if name == "" || name == "." || name == ".." {
			continue
		}
		out = append(out, name)
	}
	return out
}
