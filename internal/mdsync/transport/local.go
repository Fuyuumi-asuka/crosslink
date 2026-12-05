package transport

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Local talks to the filesystem. If Root is non-empty, relative paths are
// resolved under Root; absolute paths are used as given unless Root is set
// and the caller intends remote paths to be relative (preferred).
type Local struct {
	// Root, if set, is prepended to non-absolute paths.
	Root string
	// Name is used in error messages (e.g. "local" or "remote").
	Name string
}

// NewLocal returns a local-dir transport. name is "local" or "remote".
func NewLocal(root, name string) *Local {
	if name == "" {
		name = "local"
	}
	return &Local{Root: root, Name: name}
}

func (l *Local) resolve(path string) string {
	if path == "" {
		return path
	}
	if l.Root == "" || filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Clean(filepath.Join(l.Root, path))
}

func (l *Local) wrap(path, step string, err error, hint string) error {
	if err == nil {
		return nil
	}
	return &Error{Path: path, Step: step, Err: err, Hint: hint, Fatal: errors.Is(err, ErrUnreachable)}
}

// Read implements Transport.
func (l *Local) Read(path string) ([]byte, error) {
	full := l.resolve(path)
	data, err := os.ReadFile(full)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, l.wrap(path, "read", ErrNotFound, "check the path in .mdsync.toml")
		}
		return nil, l.wrap(path, "read", err, "check permissions and retry")
	}
	return data, nil
}

// Write implements Transport. It does not create missing parent directories.
func (l *Local) Write(path string, data []byte) error {
	full := l.resolve(path)
	parent := filepath.Dir(full)
	st, err := os.Stat(parent)
	if err != nil {
		if os.IsNotExist(err) {
			return l.wrap(path, "write", ErrParentMissing, "create the parent directory yourself, then retry; mdsync will not mkdir")
		}
		return l.wrap(path, "write", err, "check permissions and retry")
	}
	if !st.IsDir() {
		return l.wrap(path, "write", fmt.Errorf("parent is not a directory: %s", parent), "fix the path in .mdsync.toml")
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		return l.wrap(path, "write", err, "check permissions and retry")
	}
	return nil
}

// Exists implements Transport.
func (l *Local) Exists(path string) (bool, error) {
	full := l.resolve(path)
	st, err := os.Stat(full)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, l.wrap(path, "exists", err, "check permissions and retry")
	}
	return !st.IsDir(), nil
}

// ParentExists implements Transport.
func (l *Local) ParentExists(path string) (bool, error) {
	full := l.resolve(path)
	parent := filepath.Dir(full)
	st, err := os.Stat(parent)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, l.wrap(path, "parent-exists", err, "check permissions and retry")
	}
	return st.IsDir(), nil
}

// Remove implements Transport.
func (l *Local) Remove(path string) error {
	full := l.resolve(path)
	err := os.Remove(full)
	if err != nil && !os.IsNotExist(err) {
		return l.wrap(path, "remove", err, "check permissions and retry")
	}
	return nil
}

// ListBackups implements Transport. Newest first.
func (l *Local) ListBackups(filePath string) ([]string, error) {
	full := l.resolve(filePath)
	dir := filepath.Dir(full)
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, l.wrap(filePath, "list-backups", err, "check permissions and retry")
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		// Reconstruct a path in the same form as resolve() would produce.
		candidate := filepath.Join(dir, name)
		if IsBackupName(full, candidate) {
			out = append(out, l.unresolve(candidate, filePath))
		}
	}
	SortBackupsNewestFirst(out)
	return out, nil
}

// unresolve turns a full path back into the same style as filePath (so Remove can resolve it again).
func (l *Local) unresolve(full, originalLive string) string {
	// Backups live next to the live file. Build the backup path in the same
	// lexical form as originalLive, using the basename of full.
	return filepath.Join(filepath.Dir(originalLive), filepath.Base(full))
}

// Resolved returns the filesystem path for path (exported for tests).
func (l *Local) Resolved(path string) string { return l.resolve(path) }
