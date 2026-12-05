package syncer

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/newline"
)

const mergedLeft = `# 记忆

## 甲

甲的原文。

## 乙

乙的原文。
`

func TestMerge3FiveCases(t *testing.T) {
	// The five cases the in-process merge must keep identical to git merge-file -p.
	cases := []struct {
		name         string
		base, l, r   string
		wantConflict bool
	}{
		{
			name: "1-clean-different-hunks",
			base: mergedLeft,
			l:    replace1(mergedLeft, "甲的原文。", "甲已改。"),
			r:    replace1(mergedLeft, "乙的原文。", "乙已改。"),
		},
		{
			name:         "2-same-line-conflict",
			base:         mergedLeft,
			l:            replace1(mergedLeft, "甲的原文。", "甲已改。"),
			r:            replace1(mergedLeft, "甲的原文。", "乙也改了甲。"),
			wantConflict: true,
		},
		{
			name: "3-identical-changes-both-sides",
			base: "a\nb\nc\n",
			l:    "a\nB\nc\n",
			r:    "a\nB\nc\n",
		},
		{
			name: "4-only-one-side-changed",
			base: "a\nb\nc\n",
			l:    "a\nb\nc\n",
			r:    "a\nB\nc\n",
		},
		{
			name:         "5-adjacent-lines-conflict",
			base:         "line1\nline2\nline3\n",
			l:            "LINE1\nline2\nline3\n",
			r:            "line1\nLINE2\nline3\n",
			wantConflict: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, confs := merge3([]byte(tc.base), []byte(tc.l), []byte(tc.r))
			if tc.wantConflict && len(confs) == 0 {
				t.Fatalf("expected a conflict, got clean merge:\n%s", got)
			}
			if !tc.wantConflict && len(confs) != 0 {
				t.Fatalf("expected a clean merge, got %d conflicts:\n%s", len(confs), got)
			}
			want, gitConflict, err := gitMergeFile(nl([]byte(tc.l)), nl([]byte(tc.base)), nl([]byte(tc.r)))
			if err != nil {
				t.Fatalf("git merge-file (reference): %v", err)
			}
			if gitConflict != tc.wantConflict {
				t.Fatalf("test fixture mismatch: git conflict=%v, want %v", gitConflict, tc.wantConflict)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("merge3 != git merge-file\n--- merge3 ---\n%s\n--- git ---\n%s", got, want)
			}
			_, conflict, err := MergeFile([]byte(tc.l), []byte(tc.base), []byte(tc.r))
			if err != nil {
				t.Fatal(err)
			}
			if conflict != tc.wantConflict {
				t.Fatalf("MergeFile conflict=%v, want %v", conflict, tc.wantConflict)
			}
		})
	}
}

func TestMerge3MatchesGitMergeFile(t *testing.T) {
	cases := []struct {
		name       string
		base, l, r string
	}{
		{"empty-all", "", "", ""},
		{"empty-base-same-add", "", "L\n", "L\n"},
		{"empty-base-conflict", "", "L\n", "R\n"},
		{"empty-base-no-nl-conflict", "", "L", "R"},
		{"both-delete", "a\nb\n", "", ""},
		{"local-delete-remote-keep", "a\n", "", "a\n"},
		{"non-adjacent-clean", "line1\nline2\nline3\n", "LINE1\nline2\nline3\n", "line1\nline2\nLINE3\n"},
		{"both-append-conflict", "x\n", "x\nY\n", "x\nZ\n"},
		{"inserts-different-places", "a\nb\nc\n", "a\nX\nb\nc\n", "a\nb\nY\nc\n"},
		{"no-trailing-nl-conflict", "a\nb", "a\nB", "a\nC"},
		{"no-trailing-nl-identical", "a\nb", "a\nB", "a\nB"},
		{"no-trailing-nl-adjacent", "a\nb", "A\nb", "a\nB"},
		{"crlf-normalized-clean", "a\r\nb\r\nc\r\n", "A\r\nb\r\nc\r\n", "a\r\nb\r\nC\r\n"},
		{"same-insert-same-point-conflict", "a\nc\n", "a\nX\nc\n", "a\nY\nc\n"},
		{"prefix-and-suffix", "keep\nmiddle\nkeep2\n", "KEEP\nmiddle\nkeep2\n", "keep\nmiddle\nKEEP2\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, confs := merge3([]byte(tc.base), []byte(tc.l), []byte(tc.r))
			want, gitConflict, err := gitMergeFile(nl([]byte(tc.l)), nl([]byte(tc.base)), nl([]byte(tc.r)))
			if err != nil {
				t.Fatalf("git merge-file (reference): %v", err)
			}
			if gitConflict != (len(confs) > 0) {
				t.Fatalf("conflict flag merge3=%v git=%v\n--- merge3 ---\n%s\n--- git ---\n%s", len(confs) > 0, gitConflict, got, want)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("merge3 != git merge-file\n--- merge3 ---\n%s\n--- git ---\n%s", got, want)
			}
		})
	}
}

func TestMerge3DoesNotNeedGit(t *testing.T) {
	// Implementation must work even when git is not on PATH.
	t.Setenv("PATH", "/usr/bin") // keep a minimal PATH but we do not call git here
	out, confs := merge3([]byte("a\nb\n"), []byte("A\nb\n"), []byte("a\nB\n"))
	// adjacent changes → conflict, no git involved
	if len(confs) == 0 {
		t.Fatalf("expected conflict, got %q", out)
	}
	if !bytes.Contains(out, []byte("<<<<<<< local\n")) || !bytes.Contains(out, []byte(">>>>>>> remote\n")) {
		t.Fatalf("missing conflict markers:\n%s", out)
	}
}

func nl(b []byte) []byte { return newline.NormalizeLF(b) }

func replace1(s, old, new string) string {
	out := s
	if n := bytes.Count([]byte(s), []byte(old)); n != 1 {
		panic("replace1: want exactly one occurrence")
	}
	return string(bytes.Replace([]byte(out), []byte(old), []byte(new), 1))
}

func gitMergeFile(local, base, remote []byte) ([]byte, bool, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return nil, false, err
	}
	dir, err := os.MkdirTemp("", "mdsync-merge-ref-")
	if err != nil {
		return nil, false, err
	}
	defer os.RemoveAll(dir)
	write := func(name string, data []byte) error {
		return os.WriteFile(filepath.Join(dir, name), data, 0o644)
	}
	if err := write("local", local); err != nil {
		return nil, false, err
	}
	if err := write("base", base); err != nil {
		return nil, false, err
	}
	if err := write("remote", remote); err != nil {
		return nil, false, err
	}
	cmd := exec.Command("git", "merge-file", "-p", "-L", "local", "-L", "base", "-L", "remote",
		filepath.Join(dir, "local"), filepath.Join(dir, "base"), filepath.Join(dir, "remote"))
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 1 {
			return out, true, nil
		}
		stderr := []byte(nil)
		if ee != nil {
			stderr = ee.Stderr
		}
		return nil, false, errWith(err, stderr)
	}
	return out, false, nil
}

func errWith(err error, stderr []byte) error {
	if len(stderr) == 0 {
		return err
	}
	return errors.New(string(stderr) + ": " + err.Error())
}
