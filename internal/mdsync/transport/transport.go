// Package transport abstracts reading and writing each side of a sync.
package transport

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// ErrUnreachable means the other side could not be reached (exit 3).
// Callers must not write any files after this error.
var ErrUnreachable = errors.New("remote unreachable")

// ErrNotFound means the path does not exist on that side.
var ErrNotFound = errors.New("file not found")

// ErrParentMissing means the parent directory of a path does not exist.
// mdsync never creates missing parent directories for user files.
var ErrParentMissing = errors.New("parent directory does not exist")

// Transport is a read/write view of one side (local disk or a remote machine).
type Transport interface {
	// Read returns the file bytes. If the file does not exist it returns ErrNotFound.
	Read(path string) ([]byte, error)
	// Write overwrites (or creates) the file. It must not create missing parents.
	Write(path string, data []byte) error
	// Exists reports whether the file exists.
	Exists(path string) (bool, error)
	// ParentExists reports whether the parent directory of path exists.
	ParentExists(path string) (bool, error)
	// Remove deletes the file. ErrNotFound is not an error.
	Remove(path string) error
	// ListBackups returns backup paths for the live file, newest first.
	ListBackups(filePath string) ([]string, error)
}

// Error names the path, the step, and wraps a cause.
type Error struct {
	Path  string
	Step  string
	Err   error
	Hint  string
	Fatal bool // true if this is a transport/unreachable failure
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("%s: %s: %v", e.Path, e.Step, e.Err)
	if e.Hint != "" {
		msg += "; " + e.Hint
	}
	return msg
}

func (e *Error) Unwrap() error { return e.Err }

// IsUnreachable reports whether err is (or wraps) ErrUnreachable.
func IsUnreachable(err error) bool {
	return errors.Is(err, ErrUnreachable)
}

// ParentOf returns the parent directory of path, leaving Windows and POSIX
// paths in the form the caller provided (slash style preserved when possible).
func ParentOf(path string) string {
	if path == "" {
		return ""
	}
	// Prefer slash-aware trim so remote Windows paths like C:/Users/me/file.md
	// stay in slash form when they were given that way.
	if strings.Contains(path, "/") && !strings.Contains(path, `\`) {
		p := strings.TrimRight(path, "/")
		i := strings.LastIndex(p, "/")
		if i <= 0 {
			if len(p) >= 2 && p[1] == ':' {
				return p[:2] + "/"
			}
			if i == 0 {
				return "/"
			}
			return "."
		}
		return p[:i]
	}
	dir := filepath.Dir(path)
	return dir
}

// BackupName returns <file>.bak-<ts>.
func BackupName(filePath, ts string) string {
	return filePath + ".bak-" + ts
}

// IsBackupName reports whether name (a basename or full path) is a backup of live.
func IsBackupName(livePath, candidate string) bool {
	base := filepath.Base(livePath) + ".bak-"
	name := filepath.Base(candidate)
	if !strings.HasPrefix(name, base) {
		return false
	}
	rest := strings.TrimPrefix(name, base)
	// YYYYMMDD-HHMMSS, optionally followed by -N when two backups share a second.
	if len(rest) < len("20060102-150405") {
		return false
	}
	ts := rest[:len("20060102-150405")]
	if ts[8] != '-' {
		return false
	}
	if len(rest) == len(ts) {
		return true
	}
	return rest[len(ts)] == '-'
}

// SortBackupsNewestFirst sorts backup paths by the timestamp in the name (desc).
func SortBackupsNewestFirst(paths []string) {
	// implemented in backups.go to keep this file focused on the interface
	sortBackups(paths)
}
