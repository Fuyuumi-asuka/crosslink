package transport

import (
	"strings"
	"testing"
)

func TestQuoteRemote(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"/tmp/MEMORY.md", "'/tmp/MEMORY.md'"},
		{"/tmp/my notes.md", "'/tmp/my notes.md'"},
		{"/tmp/it's.md", `'/tmp/it'"'"'s.md'`},
		{"/tmp/a;rm -rf /x.md", "'/tmp/a;rm -rf /x.md'"},
		{"/tmp/$HOME/x.md", "'/tmp/$HOME/x.md'"},
		{"/tmp/$(pwd)/x.md", "'/tmp/$(pwd)/x.md'"},
		{"/tmp/a`id`.md", "'/tmp/a`id`.md'"},
	}
	for _, tt := range tests {
		if got := quoteRemote(tt.in); got != tt.want {
			t.Errorf("quoteRemote(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestWriteRemoteCommandQuotesPath(t *testing.T) {
	got := writeRemoteCommand("/docs/my notes.md")
	want := "cat > '/docs/my notes.md'"
	if got != want {
		t.Fatalf("writeRemoteCommand = %q, want %q", got, want)
	}
	// The old scp path was host:path with no quoting; this must not regress.
	if strings.Contains(got, "host:") || !strings.Contains(got, "'/docs/my notes.md'") {
		t.Fatalf("write command is not safely quoted: %q", got)
	}
}

func TestIsWindowsPath(t *testing.T) {
	yes := []string{
		"C:/Users/me/notes/MEMORY.md",
		"c:/Users/me/notes/MEMORY.md",
		`C:\Users\me\notes\MEMORY.md`,
		`D:\work\file.md`,
		`\\server\share\file.md`,
	}
	no := []string{
		"/tmp/MEMORY.md",
		"/docs/my notes.md",
		"MEMORY.md",
		"C:foo", // no slash after colon
		"",
		"win:C:/Users/me/notes/MEMORY.md", // host:path, not a path
	}
	for _, p := range yes {
		if !isWindowsPath(p) {
			t.Errorf("isWindowsPath(%q) = false, want true", p)
		}
	}
	for _, p := range no {
		if isWindowsPath(p) {
			t.Errorf("isWindowsPath(%q) = true, want false", p)
		}
	}
}

func TestSftpBatchKeepsDriveColonOutOfHostPath(t *testing.T) {
	remote := "C:/Users/me/notes/MEMORY.md"
	got := sftpPutBatch("/tmp/local", remote)
	if strings.Contains(got, "host:") || strings.Contains(got, "scp ") {
		t.Fatalf("batch looks like scp host:path: %q", got)
	}
	if !strings.Contains(got, `"/C:/Users/me/notes/MEMORY.md"`) {
		t.Fatalf("quoted Windows path missing: %q", got)
	}
	// The host is a separate sftp argument, not joined as host:C:/path.
	if strings.Contains(got, "win:C:") {
		t.Fatalf("drive colon must not be joined onto the host: %q", got)
	}
}

func TestParseSftpList(t *testing.T) {
	listing := "sftp> ls \"C:/Users/me/notes\"\n" +
		"-rw-rw-rw- 1 user group 12 Jan 01 00:00 MEMORY.md\n" +
		"-rw-rw-rw- 1 user group 12 Jan 01 00:00 MEMORY.md.bak-20261204-110000\n" +
		".\n..\n"
	names := parseSftpList(listing)
	want := map[string]bool{"MEMORY.md": true, "MEMORY.md.bak-20261204-110000": true}
	if len(names) != 2 {
		t.Fatalf("got %v", names)
	}
	for _, n := range names {
		if !want[n] {
			t.Fatalf("unexpected name %q in %v", n, names)
		}
	}
}

func TestSftpRemotePathLeadingSlash(t *testing.T) {
	cases := []struct{ in, want string }{
		{"C:/Users/me/notes/MEMORY.md", "/C:/Users/me/notes/MEMORY.md"},
		{`C:\Users\me\notes\MEMORY.md`, "/C:/Users/me/notes/MEMORY.md"},
		{"/C:/Users/me/notes/MEMORY.md", "/C:/Users/me/notes/MEMORY.md"},
		{"/tmp/MEMORY.md", "/tmp/MEMORY.md"},
	}
	for _, tt := range cases {
		if got := sftpRemotePath(tt.in); got != tt.want {
			t.Errorf("sftpRemotePath(%q) = %q, want %q", tt.in, got, tt.want)
		}
		q := sftpQuote(tt.in)
		if tt.want != "/tmp/MEMORY.md" && !strings.Contains(q, `"/C:/Users/me/notes/MEMORY.md"`) {
			t.Errorf("sftpQuote(%q) = %q, want a quoted /C:/ path", tt.in, q)
		}
	}
}
