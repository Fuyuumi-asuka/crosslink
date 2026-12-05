package history

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/state"
)

// Repo is the git-backed history at .mdsync/history/.
type Repo struct {
	Dir       string
	Workspace string
}

func openGit(workspace, dir string) (*Repo, error) {
	r := &Repo{Dir: dir, Workspace: workspace}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		if _, err := r.git("init"); err != nil {
			return nil, histErrorf("history: git init failed in %s: %v; install git and retry", dir, err)
		}
		if _, err := r.git("config", "user.name", "mdsync"); err != nil {
			return nil, err
		}
		if _, err := r.git("config", "user.email", "mdsync@local"); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (r *Repo) git(args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", r.Dir}, args...)...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return "", histErrorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(errb.String()+" "+err.Error()))
	}
	return out.String(), nil
}

func (r *Repo) blobName(localPath string) string {
	return state.Key(r.Workspace, localPath)
}

// Commit writes content for localPath and creates a commit. message should
// name the direction (push / pull / merge / rollback / sync). Returns the
// short hash (at least 7 hex digits).
func (r *Repo) Commit(localPath, message string, content []byte) (string, error) {
	name := r.blobName(localPath)
	full := filepath.Join(r.Dir, name)
	if err := os.WriteFile(full, content, 0o644); err != nil {
		return "", histErrorf("history: cannot write %s: %v", name, err)
	}
	if _, err := r.git("add", "--", name); err != nil {
		return "", histErrorf("history: git add failed for %s: %v", localPath, err)
	}
	// Skip a truly empty commit (content already recorded).
	status, err := r.git("status", "--porcelain", "--", name)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(status) == "" {
		return r.Head()
	}
	if _, err := r.git("commit", "-m", message); err != nil {
		return "", histErrorf("history: git commit failed for %s: %v", localPath, err)
	}
	return r.Head()
}

// Head returns the short hash of HEAD, or "" if the repo has no commits.
func (r *Repo) Head() (string, error) {
	out, err := r.git("rev-parse", "--verify", "--quiet", "--short=12", "HEAD")
	if err != nil {
		return "", nil
	}
	return strings.TrimSpace(out), nil
}

// Log returns up to limit lines of `git log --oneline`. Newest first.
func (r *Repo) Log(limit int) (string, error) {
	if limit <= 0 {
		limit = 10
	}
	out, err := r.git("log", "--oneline", fmt.Sprintf("-%d", limit))
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "does not have any commits") ||
			strings.Contains(msg, "bad default revision") ||
			strings.Contains(msg, "unknown revision") ||
			strings.Contains(msg, "ambiguous argument") ||
			strings.Contains(msg, "does not have any") {
			return "", nil
		}
		return "", histErrorf("history: log failed: %v; run git in %s to inspect", err, r.Dir)
	}
	return out, nil
}

// Show returns the content of localPath at rev, or os.ErrNotExist if absent.
func (r *Repo) Show(rev, localPath string) ([]byte, error) {
	if strings.TrimSpace(rev) == "" {
		return nil, histErrorf("history: revision is empty")
	}
	name := r.blobName(localPath)
	cmd := exec.Command("git", "-C", r.Dir, "show", rev+":"+name)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		msg := strings.ToLower(errb.String())
		if strings.Contains(msg, "does not exist") || strings.Contains(msg, "exists on disk, but not in") || strings.Contains(msg, "bad revision") || strings.Contains(msg, "invalid object") || strings.Contains(msg, "unknown revision") || strings.Contains(msg, "did not match") || strings.Contains(msg, "pathspec") || strings.Contains(msg, "exists, but not") || strings.Contains(msg, "not in '") {
			return nil, os.ErrNotExist
		}
		return nil, histErrorf("history: cannot read %s at %s: %s", localPath, rev, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}

// HasRev reports whether rev resolves in the repo.
func (r *Repo) HasRev(rev string) error {
	if _, err := r.git("rev-parse", "--verify", "--quiet", rev+"^{commit}"); err != nil {
		return histErrorf("history: revision %q was not found; run mdsync log to list revisions", rev)
	}
	return nil
}

// FilesInRev returns encoded blob names present in rev.
func (r *Repo) FilesInRev(rev string) ([]string, error) {
	out, err := r.git("ls-tree", "--name-only", "-r", rev)
	if err != nil {
		return nil, histErrorf("history: cannot list files at %s: %v", rev, err)
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			names = append(names, line)
		}
	}
	return names, nil
}
