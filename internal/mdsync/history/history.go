// Package history stores successful syncs under .mdsync/history/.
// If git is on PATH, the directory is a git repository (commit / log / rollback).
// If git is not installed, the same directory holds <timestamp>-<shortsha>.md
// snapshots instead. CLI semantics are the same either way. History is never
// pruned automatically; delete snapshots or git objects by hand if you need
// the space (removed revisions can no longer be rolled back).
package history

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/state"
)

// Store is the history backend used by log, rollback, and sync commits.
type Store interface {
	Commit(localPath, message string, content []byte) (string, error)
	Head() (string, error)
	Log(limit int) (string, error)
	Show(rev, localPath string) ([]byte, error)
	HasRev(rev string) error
	FilesInRev(rev string) ([]string, error)
}

// Error is a history or environment problem. The CLI maps it to exit code 4.
type Error struct {
	Msg string
}

func (e *Error) Error() string { return e.Msg }

func histErrorf(format string, args ...any) error {
	return &Error{Msg: fmt.Sprintf(format, args...)}
}

// GitAvailable reports whether git is on PATH. Tests may override lookPath.
var lookPath = exec.LookPath

func GitAvailable() bool {
	_, err := lookPath("git")
	return err == nil
}

// Open returns a git-backed store when git is available (and the directory is
// not already a snapshot-only history), otherwise a snapshot store.
func Open(workspace string) (Store, error) {
	dir := state.HistoryDir(workspace)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, histErrorf("history: cannot create %s: %v; check permissions", dir, err)
	}
	hasGitDir := dirExists(filepath.Join(dir, ".git"))
	hasSnaps := hasSnapshotFiles(dir)
	if GitAvailable() && (hasGitDir || !hasSnaps) {
		return openGit(workspace, dir)
	}
	return openSnapshot(workspace, dir)
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func hasSnapshotFiles(dir string) bool {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range ents {
		if !e.IsDir() && snapshotNameRe.MatchString(e.Name()) {
			return true
		}
	}
	return false
}
