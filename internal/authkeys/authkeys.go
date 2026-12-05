package authkeys

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Fuyuumi-asuka/crosslink/internal/key"
)

const CommentPrefix = "sshlink:"

func POSIXPath(home string) string {
	return filepath.Join(key.Dir(home), "authorized_keys")
}

func WindowsAdminPath(programData string) string {
	if programData == "" {
		programData = `C:\ProgramData`
	}
	return filepath.Join(programData, "ssh", "administrators_authorized_keys")
}

// PathFor returns the authorized_keys path for this machine.
// Windows administrator accounts must use administrators_authorized_keys.
func PathFor(home, goos, programData string, isAdmin bool) string {
	if goos == "windows" && isAdmin {
		return WindowsAdminPath(programData)
	}
	return POSIXPath(home)
}

func Comment(hostname, fingerprint string) string {
	host := strings.ReplaceAll(hostname, ":", "_")
	host = strings.ReplaceAll(host, " ", "_")
	return CommentPrefix + host + ":" + key.Fingerprint8(fingerprint)
}

func Line(pub, comment string) string {
	pub = strings.TrimSpace(pub)
	if comment == "" {
		return pub
	}
	return pub + " " + comment
}

func KeyBlob(line string) string {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return ""
	}
	f := strings.Fields(line)
	if len(f) < 2 {
		return line
	}
	return f[0] + " " + f[1]
}

func HasSSHLinkComment(line string) bool {
	for _, f := range strings.Fields(line) {
		if strings.HasPrefix(f, CommentPrefix) {
			return true
		}
	}
	return false
}

// Ensure writes pub into path with comment if that key is not already present.
// The directory is created with 0700 and the file is kept at 0600 on POSIX.
func Ensure(path, pub, comment string, dryRun bool, stdout interface{ Write([]byte) (int, error) }) (wrote bool, err error) {
	line := Line(pub, comment)
	blob := KeyBlob(line)
	existing, _ := readFile(path)
	if containsBlob(existing, blob) {
		fmt.Fprintf(asWriter(stdout), "public key already in %s; no change\n", path)
		return false, nil
	}
	if dryRun {
		fmt.Fprintf(asWriter(stdout), "dry-run: would append to %s:\n%s\n", path, line)
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(filepath.Dir(path), 0o700)
	}
	text := existing
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	text += line + "\n"
	if err := write0600(path, text); err != nil {
		return false, err
	}
	fmt.Fprintf(asWriter(stdout), "wrote 1 key to %s\n", path)
	return true, nil
}

// RemoveSSHLink deletes only lines that have an sshlink: comment.
func RemoveSSHLink(path string, dryRun bool, stdout interface{ Write([]byte) (int, error) }) (removed int, err error) {
	existing, err := readFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintf(asWriter(stdout), "no authorized_keys file at %s; nothing to remove\n", path)
			return 0, nil
		}
		return 0, err
	}
	var keep []string
	for _, line := range splitLines(existing) {
		if HasSSHLinkComment(line) {
			removed++
			continue
		}
		keep = append(keep, line)
	}
	if removed == 0 {
		fmt.Fprintf(asWriter(stdout), "no sshlink keys in %s; no change\n", path)
		return 0, nil
	}
	if dryRun {
		fmt.Fprintf(asWriter(stdout), "dry-run: would remove %d sshlink key(s) from %s\n", removed, path)
		return removed, nil
	}
	text := strings.Join(keep, "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if err := write0600(path, text); err != nil {
		return 0, err
	}
	fmt.Fprintf(asWriter(stdout), "removed %d sshlink key(s) from %s\n", removed, path)
	return removed, nil
}

func write0600(path, text string) error {
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func readFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func containsBlob(text, blob string) bool {
	if blob == "" {
		return false
	}
	for _, line := range splitLines(text) {
		if KeyBlob(line) == blob {
			return true
		}
	}
	return false
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

type writerFunc func([]byte) (int, error)

func (w writerFunc) Write(b []byte) (int, error) { return w(b) }

func asWriter(w interface{ Write([]byte) (int, error) }) interface {
	Write([]byte) (int, error)
} {
	if w == nil {
		return writerFunc(func(b []byte) (int, error) { return len(b), nil })
	}
	return w
}
