// Package state maps workspace files onto .mdsync/ metadata paths.
package state

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/newline"
)

// TimestampLayout is local time with no colons: 20261204-110233.
const TimestampLayout = "20060102-150405"

// Now returns the current local time. Tests may replace it.
var Now = func() time.Time { return time.Now() }

// FormatTS returns Now() in TimestampLayout.
func FormatTS() string { return Now().Format(TimestampLayout) }

// Dir is the .mdsync directory for a workspace.
func Dir(workspace string) string { return filepath.Join(workspace, ".mdsync") }

// BaseDir is .mdsync/base.
func BaseDir(workspace string) string { return filepath.Join(Dir(workspace), "base") }

// HistoryDir is .mdsync/history.
func HistoryDir(workspace string) string { return filepath.Join(Dir(workspace), "history") }

// ConflictsDir is .mdsync/conflicts.
func ConflictsDir(workspace string) string { return filepath.Join(Dir(workspace), "conflicts") }

// DirtyDir is .mdsync/dirty-rollback.
func DirtyDir(workspace string) string { return filepath.Join(Dir(workspace), "dirty-rollback") }

// isAbsOrRooted reports whether p is an absolute path or a rooted path starting
// with "/" or "\". On Windows, filepath.IsAbs("/tmp/ws/a") is false because a
// leading separator without a drive letter is drive-relative rather than
// volume-qualified; treating it as rooted prevents RelPath from prepending
// workspace a second time.
func isAbsOrRooted(p string) bool {
	if filepath.IsAbs(p) {
		return true
	}
	return strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\")
}

// RelPath returns a slash-separated path for naming base/conflict/dirty files.
// If localPath is inside workspace, it is relative to the workspace; otherwise
// the cleaned local path is used.
func RelPath(workspace, localPath string) string {
	abs := localPath
	if !isAbsOrRooted(abs) {
		abs = filepath.Join(workspace, localPath)
	}
	abs = filepath.Clean(abs)
	ws := filepath.Clean(workspace)
	rel, err := filepath.Rel(ws, abs)
	if err == nil && rel != "." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != ".." {
		return filepath.ToSlash(rel)
	}
	// Keep a stable, slash-separated form of the absolute path (including a
	// Windows volume as "C:/...").
	s := filepath.ToSlash(abs)
	return s
}

// EncodePath makes a relative path safe as a single path element on Windows.
// Path separators become "__" (contract with the acceptance suite). Other
// reserved characters ( : * ? " < > | ) are also replaced with "__".
func EncodePath(rel string) string {
	rel = strings.ReplaceAll(rel, "\\", "/")
	var b strings.Builder
	for _, r := range rel {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			b.WriteString("__")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Key is the encoded relative path used under base/ and dirty-rollback/.
func Key(workspace, localPath string) string {
	return EncodePath(RelPath(workspace, localPath))
}

// BaseFile is the path of the stored base content for localPath.
func BaseFile(workspace, localPath string) string {
	return filepath.Join(BaseDir(workspace), Key(workspace, localPath))
}

// DirtyFile is the dirty-rollback mark for localPath.
func DirtyFile(workspace, localPath string) string {
	return filepath.Join(DirtyDir(workspace), Key(workspace, localPath))
}

// PathHash8 is the first 8 hex digits of SHA-256 of RelPath(workspace, localPath).
// It distinguishes same-named files in different directories without putting
// the whole path into the conflict filename.
func PathHash8(workspace, localPath string) string {
	sum := sha256.Sum256([]byte(RelPath(workspace, localPath)))
	return hex.EncodeToString(sum[:])[:8]
}

// ConflictFile returns a new conflict path for localPath at timestamp ts.
// The basename is <8-hex-rel-path-hash>-<original-filename>.conflict-YYYYMMDD-HHMMSS.md.
func ConflictFile(workspace, localPath, ts string) string {
	name := PathHash8(workspace, localPath) + "-" + filepath.Base(localPath) + ".conflict-" + ts + ".md"
	return filepath.Join(ConflictsDir(workspace), name)
}

// BackupBeside returns <file>.bak-<ts> next to the live file.
func BackupBeside(filePath, ts string) string {
	return filePath + ".bak-" + ts
}

// BackupPrefix is the glob prefix for backups of filePath (the live file).
func BackupPrefix(filePath string) string {
	return filepath.Base(filePath) + ".bak-"
}

// EnsureLayout creates .mdsync subdirectories used for state.
func EnsureLayout(workspace string) error {
	for _, d := range []string{Dir(workspace), BaseDir(workspace), HistoryDir(workspace), ConflictsDir(workspace), DirtyDir(workspace)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("cannot create %s: %w", d, err)
		}
	}
	return nil
}

// HasBase reports whether a base exists for localPath.
func HasBase(workspace, localPath string) bool {
	st, err := os.Stat(BaseFile(workspace, localPath))
	return err == nil && !st.IsDir()
}

// ReadBase reads base content. ok is false if there is no base.
func ReadBase(workspace, localPath string) (data []byte, ok bool, err error) {
	p := BaseFile(workspace, localPath)
	data, err = os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read base for %s: %w", localPath, err)
	}
	return data, true, nil
}

// WriteBase stores base content for localPath.
func WriteBase(workspace, localPath string, data []byte) error {
	if err := os.MkdirAll(BaseDir(workspace), 0o755); err != nil {
		return err
	}
	return os.WriteFile(BaseFile(workspace, localPath), newline.NormalizeLF(data), 0o644)
}

// RemoveBase deletes the stored base (after a propagated delete).
func RemoveBase(workspace, localPath string) error {
	err := os.Remove(BaseFile(workspace, localPath))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// IsDirty reports whether localPath is marked dirty-rollback.
func IsDirty(workspace, localPath string) bool {
	st, err := os.Stat(DirtyFile(workspace, localPath))
	return err == nil && !st.IsDir()
}

// SetDirty writes the dirty-rollback mark. The optional note is the rev rolled back to.
func SetDirty(workspace, localPath, note string) error {
	if err := os.MkdirAll(DirtyDir(workspace), 0o755); err != nil {
		return err
	}
	return os.WriteFile(DirtyFile(workspace, localPath), []byte(note), 0o644)
}

// ClearDirty removes the dirty-rollback mark.
func ClearDirty(workspace, localPath string) error {
	err := os.Remove(DirtyFile(workspace, localPath))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// ListConflictFiles returns names of conflict files under .mdsync/conflicts/.
func ListConflictFiles(workspace string) ([]string, error) {
	ents, err := os.ReadDir(ConflictsDir(workspace))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.Contains(name, ".conflict-") && strings.HasSuffix(name, ".md") {
			out = append(out, filepath.Join(ConflictsDir(workspace), name))
		}
	}
	return out, nil
}
