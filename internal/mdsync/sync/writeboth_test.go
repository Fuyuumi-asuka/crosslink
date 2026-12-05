package syncer

import (
	"errors"
	"strings"
	"testing"

	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/transport"
)

type memFS struct {
	files     map[string][]byte
	failWrite map[string]error
}

func newMem(path string, data []byte) *memFS {
	return &memFS{files: map[string][]byte{path: append([]byte(nil), data...)}, failWrite: map[string]error{}}
}

func (m *memFS) Read(path string) ([]byte, error) {
	data, ok := m.files[path]
	if !ok {
		return nil, transport.ErrNotFound
	}
	return append([]byte(nil), data...), nil
}
func (m *memFS) Write(path string, data []byte) error {
	if err := m.failWrite[path]; err != nil {
		return err
	}
	m.files[path] = append([]byte(nil), data...)
	return nil
}
func (m *memFS) Exists(path string) (bool, error) {
	_, ok := m.files[path]
	return ok, nil
}
func (m *memFS) ParentExists(path string) (bool, error) { return true, nil }
func (m *memFS) Remove(path string) error {
	delete(m.files, path)
	return nil
}
func (m *memFS) ListBackups(filePath string) ([]string, error) { return nil, nil }

func TestWriteBothSidesRestoresRemoteIfLocalFails(t *testing.T) {
	local := newMem("L", []byte("LOCAL"))
	remote := newMem("R", []byte("REMOTE-ORIG"))
	local.failWrite["L"] = errors.New("disk full")

	err := writeBothSides(local, remote, "L", "R", []byte("MERGED"), []byte("MERGED"), []byte("REMOTE-ORIG"), true)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "was restored") {
		t.Fatalf("error should say remote was restored: %v", err)
	}
	if string(local.files["L"]) != "LOCAL" {
		t.Fatalf("local should be unchanged, got %q", local.files["L"])
	}
	if string(remote.files["R"]) != "REMOTE-ORIG" {
		t.Fatalf("remote should be restored, got %q", remote.files["R"])
	}
}

func TestWriteBothSidesWritesRemoteFirstThenLocal(t *testing.T) {
	local := newMem("L", []byte("LOCAL"))
	remote := newMem("R", []byte("REMOTE-ORIG"))
	if err := writeBothSides(local, remote, "L", "R", []byte("MERGED"), []byte("MERGED"), []byte("REMOTE-ORIG"), true); err != nil {
		t.Fatal(err)
	}
	if string(local.files["L"]) != "MERGED" || string(remote.files["R"]) != "MERGED" {
		t.Fatalf("local=%q remote=%q", local.files["L"], remote.files["R"])
	}
}

func TestWriteBothSidesRemoteFailureLeavesLocalUntouched(t *testing.T) {
	local := newMem("L", []byte("LOCAL"))
	remote := newMem("R", []byte("REMOTE-ORIG"))
	remote.failWrite["R"] = errors.New("ssh down")
	err := writeBothSides(local, remote, "L", "R", []byte("MERGED"), []byte("MERGED"), []byte("REMOTE-ORIG"), true)
	if err == nil {
		t.Fatal("expected error")
	}
	if string(local.files["L"]) != "LOCAL" {
		t.Fatalf("local was written despite remote failure: %q", local.files["L"])
	}
	if string(remote.files["R"]) != "REMOTE-ORIG" {
		t.Fatalf("remote changed: %q", remote.files["R"])
	}
}
