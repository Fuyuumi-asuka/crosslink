// Package syncer implements the mdsync 3-way merge algorithm.
package syncer

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/config"
	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/exitcode"
	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/history"
	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/newline"
	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/state"
	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/transport"
)

const (
	// Retention of .bak-* files after a successful backup.
	LocalBackupKeep  = 10
	RemoteBackupKeep = 5
)

// Options control a sync run.
type Options struct {
	DryRun      bool
	Push        bool
	Pull        bool
	AllowDelete bool
	// SkipDirty makes the run ignore dirty-rollback files (daemon).
	SkipDirty bool
}

// FileSnap is one side of a pair after the read phase.
type FileSnap struct {
	Data   []byte
	Exists bool
}

// FilePlan is the decision for one configured pair.
type FilePlan struct {
	File          config.File
	LocalPath     string
	RemotePath    string
	Local         FileSnap
	Remote        FileSnap
	Base          []byte
	HasBase       bool
	Dirty         bool
	Status        string // status label
	Action        string // no-op, push, pull, merge, conflict, pending-delete, dirty-rollback, copy-to-remote, copy-to-local, delete-remote, delete-local, skip
	NeedsHuman    bool
	Conflict      bool
	ConflictBody  []byte
	ConfigErr     string
	Message       string
	ShortHash     string
	ParentMissing bool
}

// Outcome is the result of Sync or of applying plans.
type Outcome struct {
	Code    int
	Plans   []*FilePlan
	Applied int
}

// Engine binds a workspace, transports, and history.
type Engine struct {
	Cfg    *config.Config
	Local  transport.Transport
	Remote transport.Transport
	Hist   history.Store
}

// ShortHash returns an 8-hex-character SHA-256 of data, or "missing".
func ShortHash(data []byte, exists bool) string {
	if !exists {
		return "missing"
	}
	sum := sha256.Sum256(newline.NormalizeLF(data))
	return hex.EncodeToString(sum[:])[:8]
}

func same(a, b []byte) bool {
	return bytes.Equal(newline.NormalizeLF(a), newline.NormalizeLF(b))
}

// ReadSide reads a path. Unreachable errors are returned as-is.
func ReadSide(t transport.Transport, path string) (FileSnap, error) {
	data, err := t.Read(path)
	if err != nil {
		if errors.Is(err, transport.ErrNotFound) {
			return FileSnap{}, nil
		}
		// Exists=false when not found is already handled; other errors propagate.
		if transport.IsUnreachable(err) {
			return FileSnap{}, err
		}
		// Some implementations wrap ErrNotFound in *transport.Error
		if errors.Is(err, transport.ErrNotFound) {
			return FileSnap{}, nil
		}
		return FileSnap{}, err
	}
	return FileSnap{Data: data, Exists: true}, nil
}

// PlanAll reads every file (aborting on transport failure) and decides actions.
func (e *Engine) PlanAll(opts Options) ([]*FilePlan, error) {
	if err := state.EnsureLayout(e.Cfg.Workspace); err != nil {
		return nil, fmt.Errorf("workspace: %w", err)
	}
	var plans []*FilePlan
	for _, f := range e.Cfg.Files {
		p, err := e.planOne(f, opts)
		if err != nil {
			return nil, err
		}
		plans = append(plans, p)
	}
	return plans, nil
}

func (e *Engine) planOne(f config.File, opts Options) (*FilePlan, error) {
	localPath := e.Cfg.ResolveLocal(f.Local)
	remotePath := f.Remote
	p := &FilePlan{
		File:       f,
		LocalPath:  localPath,
		RemotePath: remotePath,
	}
	loc, err := ReadSide(e.Local, localPath)
	if err != nil {
		if transport.IsUnreachable(err) {
			return nil, err
		}
		return nil, err
	}
	rem, err := ReadSide(e.Remote, remotePath)
	if err != nil {
		if transport.IsUnreachable(err) {
			return nil, err
		}
		return nil, err
	}
	base, hasBase, err := state.ReadBase(e.Cfg.Workspace, localPath)
	if err != nil {
		return nil, err
	}
	p.Local, p.Remote, p.Base, p.HasBase = loc, rem, base, hasBase
	p.Dirty = state.IsDirty(e.Cfg.Workspace, localPath)
	p.ShortHash = ShortHash(loc.Data, loc.Exists)
	e.decide(p, opts)
	return p, nil
}

func (e *Engine) decide(p *FilePlan, opts Options) {
	allowDel := opts.AllowDelete || e.Cfg.Remote.PropagateDelete

	if p.Dirty {
		if opts.SkipDirty {
			p.Status = "dirty-rollback"
			p.Action = "skip"
			p.Message = fmt.Sprintf("%s: dirty-rollback: daemon skipped this file", p.LocalPath)
			return
		}
		if !opts.Push && !opts.Pull {
			p.Status = "dirty-rollback"
			p.Action = "dirty-rollback"
			p.NeedsHuman = true
			p.Message = fmt.Sprintf("%s: dirty-rollback: plain sync will not change local, remote, or base. Re-run with sync --push to push the rolled-back content, or sync --pull to abandon the rollback", p.LocalPath)
			return
		}
		if opts.Push && opts.Pull {
			p.ConfigErr = fmt.Sprintf("%s: cannot use --push and --pull together", p.LocalPath)
			return
		}
		if opts.Push {
			// Only push if remote is unchanged (still equals base).
			if !p.HasBase || !p.Remote.Exists || !same(p.Remote.Data, p.Base) {
				p.Status = "dirty-rollback"
				p.Action = "conflict"
				p.Conflict = true
				p.Message = fmt.Sprintf("%s: --push after rollback refused because the remote side changed (or is missing); neither side was written. Resolve or use sync --pull to abandon the rollback. The dirty-rollback mark was kept", p.LocalPath)
				bodyLocal, bodyRemote := "", ""
				if p.Local.Exists {
					bodyLocal = string(p.Local.Data)
				} else {
					bodyLocal = "(local deleted)\n"
				}
				if p.Remote.Exists {
					bodyRemote = string(p.Remote.Data)
				} else {
					bodyRemote = "(remote deleted)\n"
				}
				p.ConflictBody = TwoWayConflict("local (rollback)", bodyLocal, "remote", bodyRemote)
				return
			}
			p.Status = "dirty-rollback"
			p.Action = "push"
			p.Message = fmt.Sprintf("%s: --push will send the rolled-back local content, update base, and clear dirty-rollback", p.LocalPath)
			return
		}
		// --pull abandons the rollback even if remote != base.
		if !p.Remote.Exists {
			p.ConfigErr = fmt.Sprintf("%s: sync --pull cannot abandon the rollback because the remote file is missing; restore the remote or use --push after restoring it", p.LocalPath)
			return
		}
		p.Status = "dirty-rollback"
		p.Action = "pull"
		p.Message = fmt.Sprintf("%s: --pull will abandon the rollback, take the remote content, update base, and clear dirty-rollback", p.LocalPath)
		return
	}

	if !p.HasBase {
		e.decideFirst(p, opts)
		return
	}
	e.decideWithBase(p, opts, allowDel)
}

func (e *Engine) decideFirst(p *FilePlan, opts Options) {
	switch {
	case !p.Local.Exists && !p.Remote.Exists:
		p.Status = "missing"
		p.Action = "config-error"
		p.ConfigErr = fmt.Sprintf("%s: first sync: both local (%s) and remote (%s) are missing; fix the paths in .mdsync.toml", p.LocalPath, p.LocalPath, p.RemotePath)
		return
	case p.Local.Exists && p.Remote.Exists && same(p.Local.Data, p.Remote.Data):
		p.Status = "same"
		p.Action = "create-base"
		p.Message = fmt.Sprintf("%s: first sync: both sides identical; will create base", p.LocalPath)
		return
	case p.Local.Exists && p.Remote.Exists:
		p.Status = "both-changed"
		p.Action = "conflict"
		p.Conflict = true
		p.Message = fmt.Sprintf("%s: first sync: both sides exist but differ; no automatic merge. Neither side was changed. Edit them to match, or copy one side by hand, then sync again", p.LocalPath)
		p.ConflictBody = TwoWayConflict("local", string(p.Local.Data), "remote", string(p.Remote.Data))
		return
	case p.Local.Exists && !p.Remote.Exists:
		ok, err := e.Remote.ParentExists(p.RemotePath)
		if err != nil {
			if transport.IsUnreachable(err) {
				p.ConfigErr = err.Error() // overwritten by caller? planOne already read remote so parent check could fail
			}
			p.ConfigErr = fmt.Sprintf("%s: first sync: cannot check remote parent for %s: %v", p.LocalPath, p.RemotePath, err)
			return
		}
		if !ok {
			p.Status = "only-local"
			p.Action = "config-error"
			p.ParentMissing = true
			p.ConfigErr = fmt.Sprintf("%s: first sync: local exists but the remote parent directory of %s does not exist; create that directory yourself, then retry. mdsync will not mkdir", p.LocalPath, p.RemotePath)
			return
		}
		p.Status = "only-local"
		p.Action = "copy-to-remote"
		p.Message = fmt.Sprintf("%s: first sync: remote is missing; will copy local to remote and create base", p.LocalPath)
		return
	default: // remote exists, local missing
		ok, err := e.Local.ParentExists(p.LocalPath)
		if err != nil {
			p.ConfigErr = fmt.Sprintf("%s: first sync: cannot check local parent for %s: %v", p.LocalPath, p.LocalPath, err)
			return
		}
		if !ok {
			p.Status = "only-remote"
			p.Action = "config-error"
			p.ParentMissing = true
			p.ConfigErr = fmt.Sprintf("%s: first sync: remote exists but the local parent directory of %s does not exist (likely a wrong path); create that directory yourself, then retry. mdsync will not mkdir", p.LocalPath, p.LocalPath)
			return
		}
		p.Status = "only-remote"
		p.Action = "copy-to-local"
		p.Message = fmt.Sprintf("%s: first sync: local is missing; will copy remote to local and create base", p.LocalPath)
		return
	}
}

func (e *Engine) decideWithBase(p *FilePlan, opts Options, allowDel bool) {
	l, r, b := p.Local, p.Remote, p.Base

	// Both missing after a base: report missing; do not invent a file.
	if !l.Exists && !r.Exists {
		p.Status = "missing"
		p.Action = "no-op"
		p.Message = fmt.Sprintf("%s: both sides are missing; nothing to do", p.LocalPath)
		return
	}

	// Deletes.
	if !l.Exists || !r.Exists {
		e.decideDelete(p, allowDel)
		return
	}

	// Both exist.
	lEqB := same(l.Data, b)
	rEqB := same(r.Data, b)
	lEqR := same(l.Data, r.Data)

	if lEqR {
		p.Status = "same"
		if lEqB {
			p.Action = "no-op"
			p.Message = fmt.Sprintf("%s: both sides match base; no-op", p.LocalPath)
			return
		}
		// Both sides agree but base is stale — refresh base, no file copies.
		p.Action = "update-base"
		p.Message = fmt.Sprintf("%s: both sides already match; will refresh base", p.LocalPath)
		return
	}

	if opts.Push && opts.Pull {
		p.ConfigErr = fmt.Sprintf("%s: cannot use --push and --pull together", p.LocalPath)
		return
	}

	if !lEqB && rEqB {
		if opts.Pull && !opts.Push {
			p.Status = "only-local"
			p.Action = "no-op"
			p.Message = fmt.Sprintf("%s: --pull will not push a local-only change", p.LocalPath)
			return
		}
		p.Status = "only-local"
		p.Action = "push"
		p.Message = fmt.Sprintf("%s: only local changed; will push (remote will be backed up first)", p.LocalPath)
		return
	}
	if lEqB && !rEqB {
		if opts.Push && !opts.Pull {
			p.Status = "only-remote"
			p.Action = "no-op"
			p.Message = fmt.Sprintf("%s: --push will not pull a remote-only change", p.LocalPath)
			return
		}
		p.Status = "only-remote"
		p.Action = "pull"
		p.Message = fmt.Sprintf("%s: only remote changed; will pull (local will be backed up first)", p.LocalPath)
		return
	}

	// Both changed (and they differ).
	p.Status = "both-changed"
	if opts.Push {
		p.Action = "conflict"
		p.Conflict = true
		p.Message = fmt.Sprintf("%s: both sides changed; --push will not force-push. Resolve the conflict or run a plain sync to three-way merge", p.LocalPath)
		p.ConflictBody = TwoWayConflict("local", string(l.Data), "remote", string(r.Data))
		return
	}
	if opts.Pull {
		p.Action = "conflict"
		p.Conflict = true
		p.Message = fmt.Sprintf("%s: both sides changed; --pull will not force-overwrite local. Resolve the conflict or run a plain sync to three-way merge", p.LocalPath)
		p.ConflictBody = TwoWayConflict("local", string(l.Data), "remote", string(r.Data))
		return
	}
	merged, conflict, err := MergeFile(l.Data, b, r.Data)
	if err != nil {
		p.ConfigErr = fmt.Sprintf("%s: merge-file failed: %v", p.LocalPath, err)
		return
	}
	if conflict {
		p.Action = "conflict"
		p.Conflict = true
		p.ConflictBody = merged
		p.Message = fmt.Sprintf("%s: both sides changed and the three-way merge reported conflicts. Neither side was changed; resolve the conflict file by hand, then copy the result onto both sides (or one side) and sync again", p.LocalPath)
		return
	}
	p.Action = "merge"
	// Stash merged bytes in ConflictBody is wrong; use Message and store on the plan.
	p.ConflictBody = merged // reused as payload for clean merge (not a conflict)
	p.Message = fmt.Sprintf("%s: both sides changed in different hunks; will merge and write both sides", p.LocalPath)
}

func (e *Engine) decideDelete(p *FilePlan, allowDel bool) {
	// One side missing, the other present.
	var remaining FileSnap
	var remainingIsLocal bool
	if p.Local.Exists {
		remaining = p.Local
		remainingIsLocal = true
	} else {
		remaining = p.Remote
		remainingIsLocal = false
	}
	equalsBase := same(remaining.Data, p.Base)
	if equalsBase {
		p.Status = "pending-delete"
		if !allowDel {
			p.Action = "pending-delete"
			p.NeedsHuman = true
			p.Message = fmt.Sprintf("%s: delete detected (one side is missing, the other still equals base) and was not propagated. Nothing was changed. Re-run with --allow-delete, or set propagate_delete = true in .mdsync.toml", p.LocalPath)
			return
		}
		if remainingIsLocal {
			p.Action = "delete-local"
			p.Message = fmt.Sprintf("%s: propagating delete: will backup and remove the local file, then drop base", p.LocalPath)
		} else {
			p.Action = "delete-remote"
			p.Message = fmt.Sprintf("%s: propagating delete: will backup and remove the remote file, then drop base", p.LocalPath)
		}
		return
	}
	// One deleted, the other modified → conflict, neither side changes.
	p.Status = "both-changed"
	p.Action = "conflict"
	p.Conflict = true
	left, right := "(deleted)\n", "(deleted)\n"
	if p.Local.Exists {
		left = string(p.Local.Data)
	}
	if p.Remote.Exists {
		right = string(p.Remote.Data)
	}
	p.ConflictBody = TwoWayConflict("local", left, "remote", right)
	p.Message = fmt.Sprintf("%s: one side was deleted and the other was modified; conflict. Neither side was changed (the missing file was not restored or deleted on the other side). Resolve by hand, then sync again", p.LocalPath)
}

// ExitCode aggregates plan outcomes. Transport failures are handled by the caller.
func ExitCode(plans []*FilePlan) int {
	hasConflict, hasConfig, hasHuman := false, false, false
	for _, p := range plans {
		if p.Conflict {
			hasConflict = true
		}
		if p.ConfigErr != "" {
			hasConfig = true
		}
		if p.NeedsHuman {
			hasHuman = true
		}
	}
	if hasConflict {
		return exitcode.Conflict
	}
	if hasConfig {
		return exitcode.Config
	}
	if hasHuman {
		return exitcode.NeedsHuman
	}
	return exitcode.OK
}

// Apply executes plans. If dryRun, no writes occur (conflict files too are not written).
func (e *Engine) Apply(plans []*FilePlan, opts Options) error {
	if e.Hist == nil && !opts.DryRun {
		h, err := history.Open(e.Cfg.Workspace)
		if err != nil {
			return err
		}
		e.Hist = h
	}
	for _, p := range plans {
		if opts.DryRun {
			continue
		}
		if err := e.applyOne(p); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) applyOne(p *FilePlan) error {
	if p.ConfigErr != "" || p.Action == "no-op" || p.Action == "skip" || p.Action == "pending-delete" || p.Action == "dirty-rollback" {
		return nil
	}
	ts := state.FormatTS()
	ws := e.Cfg.Workspace
	rel := state.RelPath(ws, p.LocalPath)

	writeConflict := func() error {
		if err := os.MkdirAll(state.ConflictsDir(ws), 0o755); err != nil {
			return fmt.Errorf("%s: cannot create conflicts dir: %w", p.LocalPath, err)
		}
		path := state.ConflictFile(ws, p.LocalPath, ts)
		if err := os.WriteFile(path, p.ConflictBody, 0o644); err != nil {
			return fmt.Errorf("%s: cannot write conflict file %s: %w; resolve the clash by hand", p.LocalPath, path, err)
		}
		p.Message = fmt.Sprintf("%s; conflict file: %s", p.Message, path)
		return nil
	}

	switch p.Action {
	case "conflict":
		return writeConflict()
	case "create-base", "update-base":
		if err := state.WriteBase(ws, p.LocalPath, p.Local.Data); err != nil {
			return fmt.Errorf("%s: cannot write base: %w", p.LocalPath, err)
		}
		if _, err := e.Hist.Commit(p.LocalPath, "sync "+rel, p.Local.Data); err != nil {
			return err
		}
		return nil
	case "copy-to-remote":
		if err := e.Remote.Write(p.RemotePath, newline.Apply(p.Local.Data, false, nil)); err != nil {
			return err
		}
		if err := state.WriteBase(ws, p.LocalPath, p.Local.Data); err != nil {
			return fmt.Errorf("%s: cannot write base: %w", p.LocalPath, err)
		}
		if _, err := e.Hist.Commit(p.LocalPath, "push "+rel, p.Local.Data); err != nil {
			return err
		}
		return nil
	case "copy-to-local":
		if err := e.Local.Write(p.LocalPath, newline.Apply(p.Remote.Data, false, nil)); err != nil {
			return err
		}
		if err := state.WriteBase(ws, p.LocalPath, p.Remote.Data); err != nil {
			return fmt.Errorf("%s: cannot write base: %w", p.LocalPath, err)
		}
		if _, err := e.Hist.Commit(p.LocalPath, "pull "+rel, p.Remote.Data); err != nil {
			return err
		}
		return nil
	case "push":
		if p.Remote.Exists {
			if err := backupAndPrune(e.Remote, p.RemotePath, ts, RemoteBackupKeep); err != nil {
				return fmt.Errorf("%s: backup remote before push: %v; no files were overwritten", p.LocalPath, err)
			}
		}
		if err := e.Remote.Write(p.RemotePath, newline.Apply(p.Local.Data, p.Remote.Exists, p.Remote.Data)); err != nil {
			return err
		}
		if err := state.WriteBase(ws, p.LocalPath, p.Local.Data); err != nil {
			return fmt.Errorf("%s: cannot write base: %w", p.LocalPath, err)
		}
		if p.Dirty {
			if err := state.ClearDirty(ws, p.LocalPath); err != nil {
				return err
			}
		}
		if _, err := e.Hist.Commit(p.LocalPath, "push "+rel, p.Local.Data); err != nil {
			return err
		}
		return nil
	case "pull":
		if p.Local.Exists {
			if err := backupAndPrune(e.Local, p.LocalPath, ts, LocalBackupKeep); err != nil {
				return fmt.Errorf("%s: backup local before pull: %v; no files were overwritten", p.LocalPath, err)
			}
		}
		if err := e.Local.Write(p.LocalPath, newline.Apply(p.Remote.Data, p.Local.Exists, p.Local.Data)); err != nil {
			return err
		}
		if err := state.WriteBase(ws, p.LocalPath, p.Remote.Data); err != nil {
			return fmt.Errorf("%s: cannot write base: %w", p.LocalPath, err)
		}
		if p.Dirty {
			if err := state.ClearDirty(ws, p.LocalPath); err != nil {
				return err
			}
		}
		if _, err := e.Hist.Commit(p.LocalPath, "pull "+rel, p.Remote.Data); err != nil {
			return err
		}
		return nil
	case "merge":
		merged := p.ConflictBody
		if p.Local.Exists {
			if err := backupAndPrune(e.Local, p.LocalPath, ts, LocalBackupKeep); err != nil {
				return fmt.Errorf("%s: backup local before merge: %v; no files were overwritten", p.LocalPath, err)
			}
		}
		// Use a distinct timestamp for the other side if needed — uniqueBackup handles collisions.
		if p.Remote.Exists {
			if err := backupAndPrune(e.Remote, p.RemotePath, ts, RemoteBackupKeep); err != nil {
				return fmt.Errorf("%s: backup remote before merge: %v; no files were overwritten", p.LocalPath, err)
			}
		}
		// Write remote first so a transport failure does not leave only the
		// local side updated. If local then fails, restore remote.
		localOut := newline.Apply(merged, p.Local.Exists, p.Local.Data)
		remoteOut := newline.Apply(merged, p.Remote.Exists, p.Remote.Data)
		if err := writeBothSides(e.Local, e.Remote, p.LocalPath, p.RemotePath, localOut, remoteOut, p.Remote.Data, p.Remote.Exists); err != nil {
			return err
		}
		if err := state.WriteBase(ws, p.LocalPath, merged); err != nil {
			return fmt.Errorf("%s: cannot write base: %w", p.LocalPath, err)
		}
		if _, err := e.Hist.Commit(p.LocalPath, "merge "+rel, merged); err != nil {
			return err
		}
		return nil
	case "delete-local":
		if p.Local.Exists {
			if err := backupAndPrune(e.Local, p.LocalPath, ts, LocalBackupKeep); err != nil {
				return fmt.Errorf("%s: backup local before delete: %v; file was not deleted", p.LocalPath, err)
			}
			if err := e.Local.Remove(p.LocalPath); err != nil {
				return err
			}
		}
		if err := state.RemoveBase(ws, p.LocalPath); err != nil {
			return err
		}
		if _, err := e.Hist.Commit(p.LocalPath, "delete "+rel, []byte{}); err != nil {
			return err
		}
		return nil
	case "delete-remote":
		if p.Remote.Exists {
			if err := backupAndPrune(e.Remote, p.RemotePath, ts, RemoteBackupKeep); err != nil {
				return fmt.Errorf("%s: backup remote before delete: %v; file was not deleted", p.LocalPath, err)
			}
			if err := e.Remote.Remove(p.RemotePath); err != nil {
				return err
			}
		}
		if err := state.RemoveBase(ws, p.LocalPath); err != nil {
			return err
		}
		if _, err := e.Hist.Commit(p.LocalPath, "delete "+rel, []byte{}); err != nil {
			return err
		}
		return nil
	default:
		return fmt.Errorf("%s: internal error: unknown action %q", p.LocalPath, p.Action)
	}
}

// writeBothSides writes data to remote first, then local. If the local write
// fails after the remote write succeeded, remote is restored to remotePrev
// (or removed if it did not exist) so a transport failure does not leave
// only one side changed.
func writeBothSides(localT, remoteT transport.Transport, localPath, remotePath string, localData, remoteData, remotePrev []byte, remoteExisted bool) error {
	if err := remoteT.Write(remotePath, remoteData); err != nil {
		return err
	}
	if err := localT.Write(localPath, localData); err != nil {
		var restoreErr error
		if remoteExisted {
			restoreErr = remoteT.Write(remotePath, remotePrev)
		} else {
			restoreErr = remoteT.Remove(remotePath)
		}
		if restoreErr != nil {
			return fmt.Errorf("%s: remote was updated but writing local failed: %v; also failed to restore remote %s: %v", localPath, err, remotePath, restoreErr)
		}
		return fmt.Errorf("%s: remote was updated but writing local failed: %v; remote %s was restored", localPath, err, remotePath)
	}
	return nil
}

func backupAndPrune(t transport.Transport, livePath, ts string, keep int) error {
	data, err := t.Read(livePath)
	if err != nil {
		if errors.Is(err, transport.ErrNotFound) {
			return nil
		}
		return err
	}
	name := uniqueBackupName(t, livePath, ts)
	if err := t.Write(name, data); err != nil {
		return err
	}
	backs, err := t.ListBackups(livePath)
	if err != nil {
		return err
	}
	if keep < 0 {
		keep = 0
	}
	if len(backs) > keep {
		for _, old := range backs[keep:] {
			if err := t.Remove(old); err != nil {
				return err
			}
		}
	}
	return nil
}

func uniqueBackupName(t transport.Transport, livePath, ts string) string {
	name := transport.BackupName(livePath, ts)
	ok, err := t.Exists(name)
	if err != nil || !ok {
		return name
	}
	for i := 2; i < 1000; i++ {
		cand := fmt.Sprintf("%s.bak-%s-%d", livePath, ts, i)
		ok, err := t.Exists(cand)
		if err != nil || !ok {
			return cand
		}
	}
	return fmt.Sprintf("%s.bak-%s-x", livePath, ts)
}

// FormatStatusLine is a status display line (no file body).
func FormatStatusLine(p *FilePlan) string {
	lh := ShortHash(p.Local.Data, p.Local.Exists)
	rh := ShortHash(p.Remote.Data, p.Remote.Exists)
	return fmt.Sprintf("%-16s local=%s remote=%s  %s", p.Status, lh, rh, p.LocalPath)
}

// Rollback restores rev into the local file only, backs it up, writes a history
// commit, and sets the dirty-rollback mark. Remote and base are not changed.
func Rollback(cfg *config.Config, localT transport.Transport, rev, onlyFile string) error {
	if err := state.EnsureLayout(cfg.Workspace); err != nil {
		return err
	}
	h, err := history.Open(cfg.Workspace)
	if err != nil {
		return err
	}
	if err := h.HasRev(rev); err != nil {
		return err
	}
	var targets []config.File
	if strings.TrimSpace(onlyFile) != "" {
		want := onlyFile
		if !isAbsLike(want) {
			want = cfg.ResolveLocal(onlyFile)
		} else {
			want = cfg.ResolveLocal(onlyFile)
		}
		found := false
		for _, f := range cfg.Files {
			lp := cfg.ResolveLocal(f.Local)
			if lp == want || f.Local == onlyFile || lp == onlyFile {
				targets = append(targets, f)
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("rollback: file %s is not in .mdsync.toml; add it or pass a configured --file path", onlyFile)
		}
	} else {
		targets = cfg.Files
	}

	ts := state.FormatTS()
	restored := 0
	for _, f := range targets {
		lp := cfg.ResolveLocal(f.Local)
		data, err := h.Show(rev, lp)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				if onlyFile != "" {
					return fmt.Errorf("rollback: %s is not in revision %s; pick another revision from mdsync log", lp, rev)
				}
				continue
			}
			return err
		}
		ok, err := localT.ParentExists(lp)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("rollback: parent directory of %s does not exist; create it yourself, then retry. mdsync will not mkdir", lp)
		}
		exists, err := localT.Exists(lp)
		if err != nil {
			return err
		}
		if exists {
			if err := backupAndPrune(localT, lp, ts, LocalBackupKeep); err != nil {
				return fmt.Errorf("rollback: backup %s failed: %w; the file was not changed", lp, err)
			}
		}
		if err := localT.Write(lp, data); err != nil {
			return err
		}
		rel := state.RelPath(cfg.Workspace, lp)
		if _, err := h.Commit(lp, "rollback "+rel+" to "+rev, data); err != nil {
			return err
		}
		if err := state.SetDirty(cfg.Workspace, lp, rev); err != nil {
			return fmt.Errorf("rollback: cannot write dirty-rollback mark for %s: %w", lp, err)
		}
		restored++
	}
	if restored == 0 {
		return fmt.Errorf("rollback: revision %s has no configured files; check mdsync log and --file", rev)
	}
	return nil
}

func isAbsLike(p string) bool {
	return strings.HasPrefix(p, "/") || (len(p) > 2 && p[1] == ':')
}
