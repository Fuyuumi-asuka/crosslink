package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadAndValidate(t *testing.T) {
	dir := t.TempDir()
	body := []byte(`[remote]
host = "win"
timeout_seconds = 15
propagate_delete = false

[[files]]
local = "/Users/me/notes/MEMORY.md"
remote = "C:/Users/me/notes/MEMORY.md"
`)
	if err := os.WriteFile(filepath.Join(dir, ".mdsync.toml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Remote.Host != "win" || cfg.Remote.TimeoutSeconds != 15 {
		t.Fatalf("remote: %+v", cfg.Remote)
	}
	if cfg.UsesLocalTransport() {
		t.Fatal("expected SSH transport")
	}
	if len(cfg.Files) != 1 || cfg.Files[0].Remote != "C:/Users/me/notes/MEMORY.md" {
		t.Fatalf("files: %+v", cfg.Files)
	}
}

func TestLoadMissingHostWithoutLocalDir(t *testing.T) {
	dir := t.TempDir()
	body := []byte(`[[files]]
local = "a.md"
remote = "a.md"
`)
	if err := os.WriteFile(filepath.Join(dir, ".mdsync.toml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(dir)
	if err == nil {
		t.Fatal("expected config error")
	}
	if _, ok := err.(*Error); !ok {
		t.Fatalf("want *Error, got %T", err)
	}
}

func TestLocalTransportHost(t *testing.T) {
	dir := t.TempDir()
	body := []byte(`[remote]
host = "local"

[[files]]
local = "a.md"
remote = "/tmp/other/a.md"
`)
	if err := os.WriteFile(filepath.Join(dir, ".mdsync.toml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.UsesLocalTransport() {
		t.Fatal("expected local transport")
	}
}

func TestFindWorkspace(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".mdsync.toml"), []byte("[remote]\nhost=\"h\"\n[[files]]\nlocal=\"a.md\"\nremote=\"a.md\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := FindWorkspace(sub)
	if err != nil {
		t.Fatal(err)
	}
	if got != root {
		t.Fatalf("got %q want %q", got, root)
	}
}

func TestWriteTOMLRoundTrip(t *testing.T) {
	dir := t.TempDir()
	cfg := &Config{
		Remote: Remote{Host: "win", TimeoutSeconds: 15},
		Files:  []File{{Local: "/l/MEMORY.md", Remote: "C:/r/MEMORY.md"}},
	}
	if err := WriteTOML(dir, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Remote.Host != "win" || got.Files[0].Local != "/l/MEMORY.md" {
		t.Fatalf("%+v", got)
	}
}

func TestKindLocalNoHost(t *testing.T) {
	dir := t.TempDir()
	body := []byte(`[remote]
kind = "local"
timeout_seconds = 5

[[files]]
local = "/tmp/a/MEMORY.md"
remote = "/tmp/b/MEMORY.md"
`)
	if err := os.WriteFile(filepath.Join(dir, ".mdsync.toml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.UsesLocalTransport() || cfg.EffectiveKind() != KindLocal {
		t.Fatalf("expected local kind, got %+v", cfg.Remote)
	}
}

func TestKindSSHRequiresHost(t *testing.T) {
	dir := t.TempDir()
	body := []byte(`[remote]
kind = "ssh"

[[files]]
local = "a.md"
remote = "a.md"
`)
	if err := os.WriteFile(filepath.Join(dir, ".mdsync.toml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("expected config error")
	}
}
