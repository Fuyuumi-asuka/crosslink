package sshconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func Path(home string) string {
	return filepath.Join(home, ".ssh", "config")
}

func beginMark(alias string) string {
	return "# begin sshlink: " + alias
}

func endMark(alias string) string {
	return "# end sshlink: " + alias
}

func Block(alias, host, user, identity string, port string) string {
	var b strings.Builder
	fmt.Fprintln(&b, beginMark(alias))
	fmt.Fprintf(&b, "Host %s\n", alias)
	fmt.Fprintf(&b, "    HostName %s\n", host)
	if user != "" {
		fmt.Fprintf(&b, "    User %s\n", user)
	}
	if port != "" && port != "22" {
		fmt.Fprintf(&b, "    Port %s\n", port)
	}
	fmt.Fprintf(&b, "    IdentityFile %s\n", identity)
	fmt.Fprintln(&b, "    IdentitiesOnly yes")
	fmt.Fprintln(&b, "    BatchMode yes")
	fmt.Fprintln(&b, "    ConnectTimeout 10")
	fmt.Fprintln(&b, "    StrictHostKeyChecking accept-new")
	fmt.Fprintln(&b, endMark(alias))
	return b.String()
}

// Upsert replaces or appends the marked block for alias. It never duplicates the block.
func Upsert(path, alias, host, user, identity, port string, dryRun bool, stdout interface{ Write([]byte) (int, error) }) (changed bool, err error) {
	block := Block(alias, host, user, identity, port)
	existing, err := readFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	next, replaced := replaceBlock(existing, alias, block)
	if replaced && next == existing {
		fmt.Fprintf(asWriter(stdout), "ssh config Host %q already up to date in %s; no change\n", alias, path)
		return false, nil
	}
	if dryRun {
		if replaced {
			fmt.Fprintf(asWriter(stdout), "dry-run: would update ssh config block for %q in %s\n", alias, path)
		} else {
			fmt.Fprintf(asWriter(stdout), "dry-run: would append ssh config block for %q to %s\n", alias, path)
		}
		fmt.Fprint(asWriter(stdout), block)
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	if err := write0600(path, next); err != nil {
		return false, err
	}
	if replaced {
		fmt.Fprintf(asWriter(stdout), "updated ssh config Host %q in %s\n", alias, path)
	} else {
		fmt.Fprintf(asWriter(stdout), "wrote ssh config Host %q in %s\n", alias, path)
	}
	return true, nil
}

// Remove deletes only the marked sshlink block for alias.
func Remove(path, alias string, dryRun bool, stdout interface{ Write([]byte) (int, error) }) (removed bool, err error) {
	existing, err := readFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintf(asWriter(stdout), "no ssh config at %s; nothing to remove\n", path)
			return false, nil
		}
		return false, err
	}
	next, found := stripBlock(existing, alias)
	if !found {
		fmt.Fprintf(asWriter(stdout), "no sshlink block for %q in %s; no change\n", alias, path)
		return false, nil
	}
	if dryRun {
		fmt.Fprintf(asWriter(stdout), "dry-run: would remove ssh config block for %q from %s\n", alias, path)
		return true, nil
	}
	if err := write0600(path, next); err != nil {
		return false, err
	}
	fmt.Fprintf(asWriter(stdout), "removed ssh config block for %q from %s\n", alias, path)
	return true, nil
}

// Host holds the fields we write into a marked sshlink block.
type Host struct {
	Alias, HostName, User, Port, Identity string
}

// Lookup returns the marked sshlink block for alias, if present.
func Lookup(path, alias string) (Host, bool, error) {
	var h Host
	text, err := readFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return h, false, nil
		}
		return h, false, err
	}
	begin := beginMark(alias)
	end := endMark(alias)
	in := false
	found := false
	h.Alias = alias
	for _, line := range splitLines(text) {
		trim := strings.TrimSpace(line)
		if trim == begin {
			in = true
			found = true
			continue
		}
		if !in {
			continue
		}
		if trim == end {
			break
		}
		fields := strings.Fields(trim)
		if len(fields) < 2 {
			continue
		}
		switch strings.ToLower(fields[0]) {
		case "hostname":
			h.HostName = fields[1]
		case "user":
			h.User = fields[1]
		case "port":
			h.Port = fields[1]
		case "identityfile":
			h.Identity = fields[1]
		}
	}
	return h, found, nil
}

func CountHostBlocks(path, alias string) (int, error) {
	text, err := readFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	n := 0
	for _, line := range splitLines(text) {
		if strings.TrimSpace(line) == beginMark(alias) {
			n++
		}
	}
	return n, nil
}

func replaceBlock(existing, alias, block string) (next string, replaced bool) {
	next, found := stripBlock(existing, alias)
	next = strings.TrimRight(next, "\n")
	if next != "" {
		next += "\n\n"
	}
	next += block
	if !strings.HasSuffix(next, "\n") {
		next += "\n"
	}
	return next, found
}

func stripBlock(existing, alias string) (string, bool) {
	lines := splitLines(existing)
	begin := beginMark(alias)
	end := endMark(alias)
	var out []string
	found := false
	skipping := false
	for _, line := range lines {
		if strings.TrimSpace(line) == begin {
			skipping = true
			found = true
			continue
		}
		if skipping {
			if strings.TrimSpace(line) == end {
				skipping = false
			}
			continue
		}
		out = append(out, line)
	}
	text := strings.Join(out, "\n")
	// collapse leftover extra blank lines at the ends
	text = strings.Trim(text, "\n")
	if text != "" {
		text += "\n"
	}
	return text, found
}

func write0600(path, text string) error {
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(path, 0o600)
	}
	return nil
}

func readFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func asWriter(w interface{ Write([]byte) (int, error) }) interface {
	Write([]byte) (int, error)
} {
	if w == nil {
		return writerFunc(func(b []byte) (int, error) { return len(b), nil })
	}
	return w
}

type writerFunc func([]byte) (int, error)

func (w writerFunc) Write(b []byte) (int, error) { return w(b) }
