package key

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGenerateAndLoad(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file mode is not enforceable on Windows")
	}
	dir := t.TempDir()
	k, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(dir, k); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(PrivatePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("key mode %o", st.Mode().Perm())
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if Fingerprint(loaded.Public) != Fingerprint(k.Public) {
		t.Fatalf("fingerprint changed: %s vs %s", Fingerprint(loaded.Public), Fingerprint(k.Public))
	}
	fp := Fingerprint(k.Public)
	if !strings.HasPrefix(fp, "SHA256:") {
		t.Fatalf("fingerprint %q", fp)
	}
	if len(Fingerprint8(fp)) != 8 {
		t.Fatalf("short fp %q", Fingerprint8(fp))
	}
}

func TestLoadOrCreateReusesAndPrintsFingerprint(t *testing.T) {
	dir := t.TempDir()
	var first, second bytes.Buffer
	k1, created, err := LoadOrCreate(dir, false, &first)
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	fp := Fingerprint(k1.Public)
	k2, created, err := LoadOrCreate(dir, false, &second)
	if err != nil || created {
		t.Fatalf("second should reuse: created=%v err=%v", created, err)
	}
	if Fingerprint(k2.Public) != fp {
		t.Fatal("reused key has a different fingerprint")
	}
	if !strings.Contains(second.String(), "reused existing key") {
		t.Fatalf("reuse message: %s", second.String())
	}
	if !strings.Contains(second.String(), fp) {
		t.Fatalf("reuse must print fingerprint %s, got %s", fp, second.String())
	}
	// Must not have overwritten with a new key.
	entries, _ := os.ReadDir(filepath.Join(dir, ".ssh"))
	n := 0
	for _, e := range entries {
		if strings.Contains(e.Name(), "sshlink_ed25519") {
			n++
		}
	}
	if n != 2 { // private + pub
		t.Fatalf("files: %d", n)
	}
}

func TestDryRunDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	_, created, err := LoadOrCreate(dir, true, &buf)
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if _, err := os.Stat(PrivatePath(dir)); !os.IsNotExist(err) {
		t.Fatalf("dry-run wrote a key")
	}
	if !strings.Contains(buf.String(), "SHA256:") {
		t.Fatalf("dry-run should still print a fingerprint: %s", buf.String())
	}
}
