package cli

import (
	"bytes"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Fuyuumi-asuka/crosslink/internal/exitcode"
	"github.com/Fuyuumi-asuka/crosslink/internal/key"
	"github.com/Fuyuumi-asuka/crosslink/internal/sshconfig"
)

type bufRT struct {
	rt  *Runtime
	out *bytes.Buffer
	err *bytes.Buffer
}

func newRT(t *testing.T) *bufRT {
	t.Helper()
	home := t.TempDir()
	out, errb := &bytes.Buffer{}, &bytes.Buffer{}
	rt := &Runtime{
		Home:           home,
		User:           "alice",
		GOOS:           "linux",
		Stdout:         out,
		Stderr:         errb,
		Now:            func() time.Time { return time.Date(2026, 12, 5, 7, 0, 0, 0, time.UTC) },
		Hostname:       func() (string, error) { return "alice-mac", nil },
		LookPath:       func(name string) (string, error) { return "/usr/bin/" + name, nil },
		ConnectTimeout: 2 * time.Second,
		SkipEnsureSSHD: true,
		IsAdmin:        func() bool { return false },
		DialTimeout: func(network, addr string, d time.Duration) error {
			return errors.New("closed")
		},
		LookupIP: func(host string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("8.8.8.8")}, nil
		},
		Run: func(name string, args ...string) (string, error) {
			return "", errors.New("ssh not stubbed")
		},
	}
	return &bufRT{rt: rt, out: out, err: errb}
}

func (b *bufRT) run(args ...string) int {
	b.out.Reset()
	b.err.Reset()
	b.rt.Args = args
	return Main(b.rt)
}

func TestInitJoinRoundTripAndIdempotentJoin(t *testing.T) {
	a := newRT(t)
	if code := a.run("init"); code != 0 {
		t.Fatalf("init %d err=%s", code, a.err)
	}
	if !strings.Contains(a.out.String(), "SHA256:") {
		t.Fatalf("init must print fingerprint:\n%s", a.out)
	}
	codeLine := pairCodeFrom(t, a.out.String())
	if strings.Contains(strings.ToLower(codeLine), "private") {
		t.Fatal("pair code mentions private")
	}
	// reuse prints the same fingerprint
	fp := fingerprintFrom(t, a.out.String())
	if code := a.run("init"); code != 0 {
		t.Fatal(code)
	}
	if !strings.Contains(a.out.String(), "reused existing key") || !strings.Contains(a.out.String(), fp) {
		t.Fatalf("reuse output:\n%s", a.out)
	}

	b := newRT(t)
	if code := b.run("join", codeLine); code != 0 {
		t.Fatalf("join %d err=%s out=%s", code, b.err, b.out)
	}
	if !strings.Contains(b.out.String(), "peer: alice-mac") || !strings.Contains(b.out.String(), fp) {
		t.Fatalf("join should print host and fingerprint before writing:\n%s", b.out)
	}
	keys := filepath.Join(b.rt.Home, ".ssh", "authorized_keys")
	if code := b.run("join", codeLine); code != 0 {
		t.Fatalf("join 2 %d err=%s", code, b.err)
	}
	data, _ := os.ReadFile(keys)
	if strings.Count(string(data), "ssh-ed25519") != 1 {
		t.Fatalf("expected one key line:\n%s", data)
	}
	if !strings.Contains(string(data), "sshlink:alice-mac:") {
		t.Fatalf("missing comment:\n%s", data)
	}
}

func TestConnectIdempotentAndUnreachableDoesNotWrite(t *testing.T) {
	a := newRT(t)
	if code := a.run("init"); code != 0 {
		t.Fatal(code)
	}
	a.rt.Run = func(name string, args ...string) (string, error) {
		return "ssh: connect to host 192.168.9.9 port 22: Connection refused", errors.New("exit 255")
	}
	cfg := sshconfig.Path(a.rt.Home)
	if code := a.run("connect", "192.168.9.9", "--as", "b"); code != exitcode.Connect {
		t.Fatalf("want 3, got %d err=%s", code, a.err)
	}
	if _, err := os.Stat(cfg); !os.IsNotExist(err) {
		t.Fatal("config written after failed probe")
	}

	a.rt.Run = func(name string, args ...string) (string, error) {
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "BatchMode=yes") || !strings.Contains(joined, "ConnectTimeout=") || !strings.Contains(joined, "IdentitiesOnly=yes") {
			return "missing flags", errors.New("bad flags")
		}
		if !strings.Contains(joined, "echo ok") || strings.Contains(joined, " true") {
			return "probe must use echo ok, not true", errors.New("bad args")
		}
		return "", nil
	}
	if code := a.run("connect", "192.168.1.8", "--as", "b"); code != 0 {
		t.Fatalf("connect %d err=%s out=%s", code, a.err, a.out)
	}
	if code := a.run("connect", "192.168.1.8", "--as", "b"); code != 0 {
		t.Fatalf("connect 2 %d err=%s", code, a.err)
	}
	n, err := sshconfig.CountHostBlocks(cfg, "b")
	if err != nil || n != 1 {
		t.Fatalf("host blocks=%d err=%v", n, err)
	}
	// leave an unrelated Host and disconnect only the sshlink block
	raw, _ := os.ReadFile(cfg)
	if err := os.WriteFile(cfg, append([]byte("Host keepme\n    HostName 10.1.1.1\n\n"), raw...), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := a.run("disconnect", "b"); code != 0 {
		t.Fatal(code, a.err)
	}
	got, _ := os.ReadFile(cfg)
	if strings.Contains(string(got), "Host b") || strings.Contains(string(got), "sshlink: b") {
		t.Fatalf("block remained:\n%s", got)
	}
	if !strings.Contains(string(got), "Host keepme") {
		t.Fatalf("unrelated Host removed:\n%s", got)
	}
}

func TestDoctorUnauthorizedKey(t *testing.T) {
	a := newRT(t)
	if code := a.run("init"); code != 0 {
		t.Fatal(code)
	}
	a.rt.DialTimeout = func(network, addr string, d time.Duration) error { return nil }
	a.rt.Run = func(name string, args ...string) (string, error) {
		return "Permission denied (publickey).", errors.New("exit 255")
	}
	if code := a.run("doctor", "--host", "b"); code != exitcode.Connect {
		t.Fatalf("want 3 got %d\n%s\n%s", code, a.out, a.err)
	}
	if !strings.Contains(a.out.String(), "fail") || !strings.Contains(a.out.String(), "ssh-auth") {
		t.Fatalf("doctor output:\n%s", a.out)
	}
}

func TestDryRunMakesNoFiles(t *testing.T) {
	a := newRT(t)
	if code := a.run("init", "--dry-run"); code != 0 {
		t.Fatal(code, a.err)
	}
	if entries, _ := os.ReadDir(a.rt.Home); len(entries) != 0 {
		t.Fatalf("init --dry-run created files: %v", entries)
	}
	// Need a real pair code: generate one in memory via a second home, then dry-run join on a fresh home.
	b := newRT(t)
	if code := b.run("init"); code != 0 {
		t.Fatal(code)
	}
	pc := pairCodeFrom(t, b.out.String())
	c := newRT(t)
	if code := c.run("join", pc, "--dry-run"); code != 0 {
		t.Fatal(code, c.err)
	}
	if _, err := os.Stat(filepath.Join(c.rt.Home, ".ssh", "authorized_keys")); !os.IsNotExist(err) {
		t.Fatal("join --dry-run wrote authorized_keys")
	}
	d := newRT(t)
	if code := d.run("init"); code != 0 {
		t.Fatal(code)
	}
	// snapshot tree
	before := tree(d.rt.Home)
	d.rt.Run = func(name string, args ...string) (string, error) { return "", nil }
	if code := d.run("connect", "10.0.0.8", "--as", "b", "--dry-run"); code != 0 {
		t.Fatal(code, d.err)
	}
	if after := tree(d.rt.Home); after != before {
		t.Fatalf("connect --dry-run changed files:\nbefore %s\nafter %s", before, after)
	}
	if code := d.run("disconnect", "b", "--dry-run"); code != 0 {
		t.Fatal(code)
	}
	if after := tree(d.rt.Home); after != before {
		t.Fatalf("disconnect --dry-run changed files")
	}
	if code := c.run("unjoin", "--dry-run"); code != 0 {
		t.Fatal(code)
	}
}

func TestRejectPublicAddressUnlessAllowPublic(t *testing.T) {
	a := newRT(t)
	if code := a.run("init"); code != 0 {
		t.Fatal(code)
	}
	a.rt.Run = func(name string, args ...string) (string, error) { return "", nil }
	if code := a.run("connect", "8.8.8.8", "--as", "dns"); code != exitcode.Usage {
		t.Fatalf("want usage, got %d err=%s", code, a.err)
	}
	if _, err := os.Stat(sshconfig.Path(a.rt.Home)); !os.IsNotExist(err) {
		t.Fatal("wrote config for public address")
	}
	if code := a.run("connect", "8.8.8.8", "--as", "dns", "--allow-public"); code != 0 {
		t.Fatalf("allow-public %d err=%s", code, a.err)
	}
	if !strings.Contains(a.err.String(), "warning") || !strings.Contains(a.err.String(), "public") {
		t.Fatalf("missing public warning: %s", a.err)
	}
}

func TestInitRejectsPublicFlag(t *testing.T) {
	a := newRT(t)
	if code := a.run("init", "--public"); code != exitcode.Usage {
		t.Fatalf("got %d err=%s", code, a.err)
	}
	if _, err := os.Stat(key.PrivatePath(a.rt.Home)); !os.IsNotExist(err) {
		t.Fatal("init --public must not write a key")
	}
}

func TestUnjoinLeavesOthers(t *testing.T) {
	a := newRT(t)
	if code := a.run("init"); code != 0 {
		t.Fatal(code)
	}
	pc := pairCodeFrom(t, a.out.String())
	b := newRT(t)
	other := "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABgQCother not-ours\n"
	keys := filepath.Join(b.rt.Home, ".ssh", "authorized_keys")
	os.MkdirAll(filepath.Dir(keys), 0o700)
	os.WriteFile(keys, []byte(other), 0o600)
	if code := b.run("join", pc); code != 0 {
		t.Fatal(code, b.err)
	}
	if code := b.run("unjoin"); code != 0 {
		t.Fatal(code, b.err)
	}
	got, _ := os.ReadFile(keys)
	if strings.Contains(string(got), "sshlink:") {
		t.Fatalf("sshlink key remained:\n%s", got)
	}
	if !strings.Contains(string(got), "ssh-rsa") || !strings.Contains(string(got), "not-ours") {
		t.Fatalf("foreign key removed:\n%s", got)
	}
}

func pairCodeFrom(t *testing.T, out string) string {
	t.Helper()
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		if strings.Contains(l, "pair code") && i+1 < len(lines) {
			return strings.TrimSpace(lines[i+1])
		}
	}
	t.Fatalf("no pair code in:\n%s", out)
	return ""
}

func fingerprintFrom(t *testing.T, out string) string {
	t.Helper()
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "fingerprint: ") {
			return strings.TrimPrefix(l, "fingerprint: ")
		}
	}
	t.Fatalf("no fingerprint in:\n%s", out)
	return ""
}

func tree(root string) string {
	var b strings.Builder
	filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		if !info.IsDir() {
			data, _ := os.ReadFile(path)
			b.WriteString(rel + " " + string(data) + "\n")
		}
		return nil
	})
	return b.String()
}

func TestConnectPortFlag(t *testing.T) {
	a := newRT(t)
	if code := a.run("init"); code != 0 {
		t.Fatal(code)
	}
	var got string
	a.rt.Run = func(name string, args ...string) (string, error) {
		got = strings.Join(args, " ")
		return "", nil
	}
	if code := a.run("connect", "192.168.1.8", "--as", "b", "--port", "2222"); code != 0 {
		t.Fatalf("code %d err=%s", code, a.err)
	}
	if !strings.Contains(got, "-p 2222") {
		t.Fatalf("probe args missing --port: %s", got)
	}
	cfg, _ := os.ReadFile(sshconfig.Path(a.rt.Home))
	if !strings.Contains(string(cfg), "Port 2222") {
		t.Fatalf("config missing Port 2222:\n%s", cfg)
	}
	if !strings.Contains(string(cfg), "StrictHostKeyChecking accept-new") {
		t.Fatalf("config missing accept-new:\n%s", cfg)
	}
	if code := a.run("connect", "192.168.1.8", "--port", "foo", "--as", "b"); code != exitcode.Usage {
		t.Fatalf("bad --port want 1 got %d err=%s", code, a.err)
	}
}

func TestJoinNoSSHDExit5StillWritesKey(t *testing.T) {
	a := newRT(t)
	if code := a.run("init"); code != 0 {
		t.Fatal(code)
	}
	pc := pairCodeFrom(t, a.out.String())
	b := newRT(t)
	b.rt.SkipEnsureSSHD = false
	b.rt.DialTimeout = func(network, addr string, d time.Duration) error {
		return errors.New("connection refused")
	}
	if code := b.run("join", pc); code != exitcode.NeedHuman {
		t.Fatalf("want 5, got %d err=%s out=%s", code, b.err, b.out)
	}
	keys := filepath.Join(b.rt.Home, ".ssh", "authorized_keys")
	data, err := os.ReadFile(keys)
	if err != nil || !strings.Contains(string(data), "ssh-ed25519") {
		t.Fatalf("key should still be written: err=%v body=%s", err, data)
	}
}

func TestDoctorHostProbeUsesEchoOK(t *testing.T) {
	a := newRT(t)
	if code := a.run("init"); code != 0 {
		t.Fatal(code)
	}
	a.rt.DialTimeout = func(network, addr string, d time.Duration) error { return nil }
	var got string
	a.rt.Run = func(name string, args ...string) (string, error) {
		got = strings.Join(args, " ")
		return "ok\n", nil
	}
	if code := a.run("doctor", "--host", "b"); code != 0 {
		t.Fatalf("code %d err=%s out=%s", code, a.err, a.out)
	}
	if !strings.Contains(got, "echo ok") || strings.Contains(got, " true") {
		t.Fatalf("doctor probe must use echo ok, not true: %s", got)
	}
	if strings.Contains(a.out.String(), " true") {
		t.Fatalf("doctor output still mentions true:\n%s", a.out)
	}
}

func TestConnectHomeIdentityAndDoctorConfig(t *testing.T) {
	a := newRT(t)
	home := t.TempDir()
	if code := a.run("init", "--home", home); code != 0 {
		t.Fatalf("init %d err=%s", code, a.err)
	}
	a.rt.Run = func(name string, args ...string) (string, error) { return "ok\n", nil }
	if code := a.run("connect", "192.168.1.8", "--as", "b", "--home", home); code != 0 {
		t.Fatalf("connect %d err=%s", code, a.err)
	}
	cfg, err := os.ReadFile(sshconfig.Path(home))
	if err != nil {
		t.Fatal(err)
	}
	wantID := key.PrivatePath(home)
	if abs, err := filepath.Abs(wantID); err == nil {
		wantID = abs
	}
	if !strings.Contains(string(cfg), "IdentityFile "+wantID) {
		t.Fatalf("IdentityFile should be the key under --home:\n%s", cfg)
	}
	if strings.Contains(string(cfg), "IdentityFile ~/.ssh/sshlink_ed25519") {
		t.Fatalf("IdentityFile still tilde despite --home:\n%s", cfg)
	}

	a.rt.DialTimeout = func(network, addr string, d time.Duration) error { return nil }
	var got string
	a.rt.Run = func(name string, args ...string) (string, error) {
		got = strings.Join(args, " ")
		return "ok\n", nil
	}
	if code := a.run("doctor", "--host", "b", "--home", home); code != 0 {
		t.Fatalf("doctor %d err=%s out=%s", code, a.err, a.out)
	}
	wantF := sshconfig.Path(home)
	if !strings.Contains(got, "-F "+wantF) {
		t.Fatalf("doctor --home probe must use -F %s, got %s", wantF, got)
	}
	if !strings.Contains(got, "echo ok") {
		t.Fatalf("probe: %s", got)
	}
}

func TestConnectWithoutHomeKeepsTildeIdentity(t *testing.T) {
	a := newRT(t)
	if code := a.run("init"); code != 0 {
		t.Fatal(code)
	}
	a.rt.Run = func(name string, args ...string) (string, error) { return "", nil }
	if code := a.run("connect", "192.168.1.8", "--as", "b"); code != 0 {
		t.Fatalf("connect %d err=%s", code, a.err)
	}
	cfg, _ := os.ReadFile(sshconfig.Path(a.rt.Home))
	if !strings.Contains(string(cfg), "IdentityFile ~/.ssh/sshlink_ed25519") {
		t.Fatalf("default IdentityFile should stay tilde:\n%s", cfg)
	}

	a.rt.DialTimeout = func(network, addr string, d time.Duration) error { return nil }
	var got string
	a.rt.Run = func(name string, args ...string) (string, error) {
		got = strings.Join(args, " ")
		return "ok\n", nil
	}
	if code := a.run("doctor", "--host", "b"); code != 0 {
		t.Fatalf("doctor %d err=%s out=%s", code, a.err, a.out)
	}
	if strings.Contains(got, "-F ") {
		t.Fatalf("doctor without --home must not pass -F: %s", got)
	}
}
