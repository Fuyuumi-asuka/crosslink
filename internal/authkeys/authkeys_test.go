package authkeys

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const pubA = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
const pubB = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"

func TestEnsureIdempotent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file mode is not enforceable on Windows")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, ".ssh", "authorized_keys")
	var buf bytes.Buffer
	comment := Comment("alice-mac", "SHA256:abcdefghijklmnop")
	if !strings.HasPrefix(comment, "sshlink:alice-mac:abcdefgh") {
		t.Fatalf("comment %q", comment)
	}
	w, err := Ensure(path, pubA, comment, false, &buf)
	if err != nil || !w {
		t.Fatalf("wrote=%v err=%v", w, err)
	}
	buf.Reset()
	w, err = Ensure(path, pubA, comment, false, &buf)
	if err != nil || w {
		t.Fatalf("second write should be no-op: wrote=%v err=%v", w, err)
	}
	data, _ := os.ReadFile(path)
	if strings.Count(string(data), pubA) != 1 {
		t.Fatalf("expected one copy of the key:\n%s", data)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
}

func TestUnjoinOnlyRemovesSSHLinkLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "authorized_keys")
	text := pubB + " someone-else\n" + pubA + " sshlink:alice-mac:abcdefgh\n" + "ssh-rsa AAAA leftover\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	n, err := RemoveSSHLink(path, false, &buf)
	if err != nil || n != 1 {
		t.Fatalf("removed=%d err=%v", n, err)
	}
	got, _ := os.ReadFile(path)
	s := string(got)
	if strings.Contains(s, "sshlink:") {
		t.Fatalf("sshlink line remained: %s", s)
	}
	if !strings.Contains(s, pubB) || !strings.Contains(s, "ssh-rsa AAAA leftover") {
		t.Fatalf("other keys were touched: %s", s)
	}
}

func TestWindowsAdminPath(t *testing.T) {
	p := PathFor(`/tmp/home`, "windows", `C:\ProgramData`, true)
	if !strings.Contains(filepath.ToSlash(p), "ProgramData/ssh/administrators_authorized_keys") &&
		p != `C:\ProgramData\ssh\administrators_authorized_keys` {
		// On Linux test host, Join will use / ; accept either slash style of the last components.
		if !strings.HasSuffix(filepath.ToSlash(p), "ssh/administrators_authorized_keys") {
			t.Fatalf("path %q", p)
		}
	}
	p2 := PathFor(`/tmp/home`, "linux", "", false)
	if filepath.Base(p2) != "authorized_keys" {
		t.Fatalf("posix path %q", p2)
	}
}

func TestDryRunEnsureNoWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "authorized_keys")
	var buf bytes.Buffer
	w, err := Ensure(path, pubA, Comment("h", "SHA256:aaaaaaaa"), true, &buf)
	if err != nil || w {
		t.Fatalf("wrote=%v err=%v", w, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote authorized_keys")
	}
}
