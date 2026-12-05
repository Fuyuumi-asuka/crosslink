package state

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestEncodePathWindowsSafe(t *testing.T) {
	got := EncodePath(`a/MEMORY.md`)
	if got != "a__MEMORY.md" {
		t.Fatalf("expected separators as __, got %q", got)
	}
	if strings.ContainsAny(got, `/\:*?"<>|`) {
		t.Fatalf("unsafe encode: %q", got)
	}
	if got == EncodePath(`b/MEMORY.md`) {
		t.Fatal("different relative paths must not collide")
	}
	if !strings.Contains(got, "MEMORY.md") {
		t.Fatalf("expected original name to remain visible: %q", got)
	}
}

func TestConflictFilePattern(t *testing.T) {
	ws := "/tmp/ws"
	p := ConflictFile(ws, filepath.Join(ws, "a", "MEMORY.md"), "20261204-110233")
	if strings.Contains(p, ":") && !strings.HasPrefix(p, "/tmp") {
		t.Fatalf("colon in name: %q", p)
	}
	base := filepath.Base(p)
	re := regexp.MustCompile(`(?i)^[0-9a-f]{8}-MEMORY\.md\.conflict-20261204-110233\.md$`)
	if !re.MatchString(base) {
		t.Fatalf("name: %q, want <8-hex>-MEMORY.md.conflict-20261204-110233.md", base)
	}
	if strings.Contains(base, "/") || strings.Contains(base, "\\") {
		t.Fatalf("raw separator in basename: %q", base)
	}
	// Do not encode the whole path into the filename.
	if strings.Contains(base, "__") || strings.Contains(base, "tmp") {
		t.Fatalf("path leaked into conflict name: %q", base)
	}
	other := filepath.Base(ConflictFile(ws, filepath.Join(ws, "b", "MEMORY.md"), "20261204-110233"))
	if base == other {
		t.Fatalf("same basename in different dirs must not collide: %q", base)
	}
	if !strings.HasPrefix(other, PathHash8(ws, filepath.Join(ws, "b", "MEMORY.md"))+"-") {
		t.Fatalf("hash prefix mismatch: %q", other)
	}
	again := filepath.Base(ConflictFile(ws, filepath.Join(ws, "a", "MEMORY.md"), "20261204-110233"))
	if again != base {
		t.Fatalf("hash should be stable: %q vs %q", base, again)
	}
	// Files outside the workspace still use a short hash, not an encoded absolute path.
	absBase := filepath.Base(ConflictFile(ws, "/workspace/mdsync-011-run/MEMORY.md", "20261204-110233"))
	if !re.MatchString(absBase) {
		t.Fatalf("outside-workspace name: %q", absBase)
	}
	if strings.Contains(absBase, "workspace") || strings.Contains(absBase, "mdsync-011") || strings.Contains(absBase, "__") {
		t.Fatalf("absolute path leaked into conflict name: %q", absBase)
	}
}

func TestBackupBeside(t *testing.T) {
	got := BackupBeside("/notes/MEMORY.md", "20261204-110233")
	if got != "/notes/MEMORY.md.bak-20261204-110233" {
		t.Fatalf("got %q", got)
	}
}

func TestRelPathInsideWorkspace(t *testing.T) {
	ws := "/tmp/ws"
	got := RelPath(ws, "/tmp/ws/notes/MEMORY.md")
	if got != "notes/MEMORY.md" {
		t.Fatalf("got %q", got)
	}
	if rel := RelPath(ws, "notes/MEMORY.md"); rel != "notes/MEMORY.md" {
		t.Fatalf("relative input: got %q", rel)
	}
	if out := RelPath(ws, "/workspace/other/MEMORY.md"); out != "/workspace/other/MEMORY.md" {
		t.Fatalf("outside workspace: got %q", out)
	}
	// Exercise native platform TempDir paths (including Windows drive letters).
	nativeWS := t.TempDir()
	nativeFile := filepath.Join(nativeWS, "notes", "MEMORY.md")
	if got := RelPath(nativeWS, nativeFile); got != "notes/MEMORY.md" {
		t.Fatalf("native workspace path: got %q", got)
	}
}
