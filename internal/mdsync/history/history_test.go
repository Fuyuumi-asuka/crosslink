package history

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/state"
)

func TestSnapshotCommitLogRollback(t *testing.T) {
	lookPath = func(string) (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { lookPath = exec.LookPath })

	ws := t.TempDir()
	local := filepath.Join(ws, "MEMORY.md")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ws)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.(*snapshotStore); !ok {
		t.Fatalf("expected snapshot store without git, got %T", s)
	}

	rev1, err := s.Commit(local, "sync MEMORY.md", []byte("# 记忆\n\n这是第一段。\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rev1) < 7 {
		t.Fatalf("rev too short: %q", rev1)
	}
	rev2, err := s.Commit(local, "push MEMORY.md", []byte("# 记忆\n\n这是本地改过的第一段。\n"))
	if err != nil {
		t.Fatal(err)
	}
	if rev1 == rev2 {
		t.Fatal("second commit should have a new rev")
	}

	log, err := s.Log(20)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log, rev2) || !strings.Contains(log, "push MEMORY.md") {
		t.Fatalf("log missing latest: %s", log)
	}
	// newest first
	if i2, i1 := strings.Index(log, rev2), strings.Index(log, rev1); i2 < 0 || i1 < 0 || i2 > i1 {
		t.Fatalf("log should be newest first:\n%s", log)
	}

	hist := state.HistoryDir(ws)
	if _, err := os.Stat(filepath.Join(hist, ".git")); err == nil {
		t.Fatal("snapshot history must not write .git")
	}
	if _, err := os.Stat(filepath.Join(hist, "HEAD")); err == nil {
		t.Fatal("snapshot history must not write HEAD")
	}
	re := regexp.MustCompile(`(?i)^\d{8}-\d{6}-[0-9a-f]{7,}\.md$`)
	ents, err := os.ReadDir(hist)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, e := range ents {
		if !e.IsDir() && re.MatchString(e.Name()) {
			found++
		}
	}
	if found < 2 {
		t.Fatalf("want at least 2 snapshot files, dir=%v", names(ents))
	}

	got, err := s.Show(rev1, local)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "这是第一段") {
		t.Fatalf("show(rev1) = %q", got)
	}
	if err := s.HasRev(rev1[:7]); err != nil {
		t.Fatalf("prefix should resolve: %v", err)
	}

	// empty commit returns head
	again, err := s.Commit(local, "push MEMORY.md", []byte("# 记忆\n\n这是本地改过的第一段。\n"))
	if err != nil {
		t.Fatal(err)
	}
	if again != rev2 {
		t.Fatalf("unchanged content should return head %s, got %s", rev2, again)
	}

	rev3, err := s.Commit(local, "rollback MEMORY.md to "+rev1, []byte("# 记忆\n\n这是第一段。\n"))
	if err != nil {
		t.Fatal(err)
	}
	log2, _ := s.Log(20)
	if strings.Count(log2, "\n") <= strings.Count(log, "\n") {
		t.Fatalf("rollback should add a history line:\n%s", log2)
	}
	if !strings.Contains(log2, rev3) {
		t.Fatalf("log missing rollback rev:\n%s", log2)
	}
}

func TestOpenUsesGitWhenAvailable(t *testing.T) {
	if !GitAvailable() {
		t.Skip("git not on PATH")
	}
	ws := t.TempDir()
	s, err := Open(ws)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.(*Repo); !ok {
		t.Fatalf("expected git repo, got %T", s)
	}
	local := filepath.Join(ws, "MEMORY.md")
	rev, err := s.Commit(local, "sync MEMORY.md", []byte("hello\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rev) < 7 {
		t.Fatalf("rev too short: %q", rev)
	}
	out, err := s.Log(10)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "sync MEMORY.md") {
		t.Fatalf("git log: %s", out)
	}
}

func names(ents []os.DirEntry) []string {
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}
