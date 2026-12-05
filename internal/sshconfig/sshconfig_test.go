package sshconfig

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpsertIdempotentAndDisconnectIsolated(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".ssh", "config")
	other := "Host already\n    HostName 10.0.0.9\n    User you\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := Upsert(path, "b", "192.168.1.8", "bob", "~/.ssh/sshlink_ed25519", "", false, &buf); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	if _, err := Upsert(path, "b", "192.168.1.8", "bob", "~/.ssh/sshlink_ed25519", "", false, &buf); err != nil {
		t.Fatal(err)
	}
	n, err := CountHostBlocks(path, "b")
	if err != nil || n != 1 {
		t.Fatalf("blocks=%d err=%v", n, err)
	}
	got, _ := os.ReadFile(path)
	s := string(got)
	if strings.Count(s, "# begin sshlink: b") != 1 || strings.Count(s, "Host b") != 1 {
		t.Fatalf("duplicated block:\n%s", s)
	}
	if !strings.Contains(s, "Host already") || !strings.Contains(s, "10.0.0.9") {
		t.Fatalf("unrelated Host was changed:\n%s", s)
	}
	if _, err := Remove(path, "b", false, &buf); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(path)
	s = string(got)
	if strings.Contains(s, "sshlink") || strings.Contains(s, "Host b") {
		t.Fatalf("block not removed:\n%s", s)
	}
	if !strings.Contains(s, "Host already") {
		t.Fatalf("unrelated Host was removed:\n%s", s)
	}
}

func TestDryRunNoWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config")
	var buf bytes.Buffer
	if _, err := Upsert(path, "b", "10.0.0.1", "a", "~/.ssh/sshlink_ed25519", "", true, &buf); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote config")
	}
}
