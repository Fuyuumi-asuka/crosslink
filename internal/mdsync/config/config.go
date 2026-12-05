// Package config loads and validates .mdsync.toml.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/exitcode"
)

// Config is a workspace .mdsync.toml plus the directory that holds it.
type Config struct {
	Workspace string
	Remote    Remote `toml:"remote"`
	Files     []File `toml:"files"`
}

// Remote describes the other machine.
type Remote struct {
	// Kind is "local" or "ssh". An omitted kind defaults to "ssh" unless
	// LocalDir is set or Host is "local". When kind is "local", Files[].Remote
	// is a path on this machine and SSH is not used.
	Kind            string `toml:"kind"`
	Host            string `toml:"host"`
	TimeoutSeconds  int    `toml:"timeout_seconds"`
	PropagateDelete bool   `toml:"propagate_delete"`
	// LocalDir, if set, uses the local-dir transport rooted at this directory
	// instead of SSH. Remote file paths are resolved relative to LocalDir
	// unless they are absolute.
	LocalDir string `toml:"local_dir"`
}

// File is one local/remote Markdown pair.
type File struct {
	Local  string `toml:"local"`
	Remote string `toml:"remote"`
}

// Error is a configuration error (process exit 4).
type Error struct {
	Msg string
}

func (e *Error) Error() string { return e.Msg }

func (e *Error) ExitCode() int { return exitcode.Config }

// FindWorkspace walks from start (or cwd) up looking for .mdsync.toml.
func FindWorkspace(start string) (string, error) {
	if start == "" {
		var err error
		start, err = os.Getwd()
		if err != nil {
			return "", &Error{Msg: fmt.Sprintf("config: cannot read working directory: %v", err)}
		}
	}
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", &Error{Msg: fmt.Sprintf("config: invalid workspace path %q: %v", start, err)}
	}
	for {
		candidate := filepath.Join(dir, ".mdsync.toml")
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", &Error{Msg: fmt.Sprintf("config: no .mdsync.toml found from %q upward; run mdsync init in the workspace first", start)}
		}
		dir = parent
	}
}

// Load reads and validates .mdsync.toml in workspace.
func Load(workspace string) (*Config, error) {
	path := filepath.Join(workspace, ".mdsync.toml")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &Error{Msg: fmt.Sprintf("config: cannot read %s: %v", path, err)}
	}
	cfg := &Config{Workspace: workspace}
	if err := toml.Unmarshal(data, cfg); err != nil {
		return nil, &Error{Msg: fmt.Sprintf("config: cannot parse %s: %v; fix the TOML and retry", path, err)}
	}
	cfg.Workspace = workspace
	if cfg.Remote.TimeoutSeconds <= 0 {
		cfg.Remote.TimeoutSeconds = 15
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate checks required fields.
func (c *Config) Validate() error {
	if len(c.Files) == 0 {
		return &Error{Msg: "config: .mdsync.toml has no [[files]] entries; add at least one local/remote pair"}
	}
	k := strings.ToLower(strings.TrimSpace(c.Remote.Kind))
	if k != "" && k != KindLocal && k != KindSSH {
		return &Error{Msg: fmt.Sprintf("config: [remote].kind must be %q or %q, got %q", KindLocal, KindSSH, c.Remote.Kind)}
	}
	if !c.UsesLocalTransport() && strings.TrimSpace(c.Remote.Host) == "" {
		return &Error{Msg: "config: [remote].host is empty; set an SSH config alias, or set [remote].kind = \"local\" with local/remote paths on this machine"}
	}
	for i, f := range c.Files {
		if strings.TrimSpace(f.Local) == "" || strings.TrimSpace(f.Remote) == "" {
			return &Error{Msg: fmt.Sprintf("config: files[%d] needs both local and remote paths", i)}
		}
	}
	return nil
}

// KindLocal and KindSSH are values of [remote].kind.
const (
	KindLocal = "local"
	KindSSH   = "ssh"
)

// UsesLocalTransport reports whether sync should use the local-dir transport.
func (c *Config) UsesLocalTransport() bool {
	k := strings.ToLower(strings.TrimSpace(c.Remote.Kind))
	if k == KindLocal {
		return true
	}
	if k == KindSSH {
		return false
	}
	// Omitted kind defaults to ssh, except for the local-dir conveniences
	// (local_dir set, or host "local") used by init and mid-drop tests.
	if strings.TrimSpace(c.Remote.LocalDir) != "" {
		return true
	}
	h := strings.TrimSpace(c.Remote.Host)
	return strings.EqualFold(h, "local")
}

// EffectiveKind returns "local" or "ssh".
func (c *Config) EffectiveKind() string {
	if c.UsesLocalTransport() {
		return KindLocal
	}
	return KindSSH
}

// WriteTOML writes cfg to workspace/.mdsync.toml.
func WriteTOML(workspace string, cfg *Config) error {
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		return &Error{Msg: fmt.Sprintf("config: cannot create workspace %s: %v", workspace, err)}
	}
	type fileTOML struct {
		Local  string `toml:"local"`
		Remote string `toml:"remote"`
	}
	type remoteTOML struct {
		Kind            string `toml:"kind,omitempty"`
		Host            string `toml:"host,omitempty"`
		TimeoutSeconds  int    `toml:"timeout_seconds"`
		PropagateDelete bool   `toml:"propagate_delete"`
		LocalDir        string `toml:"local_dir,omitempty"`
	}
	out := struct {
		Remote remoteTOML `toml:"remote"`
		Files  []fileTOML `toml:"files"`
	}{
		Remote: remoteTOML{
			Kind:            cfg.Remote.Kind,
			Host:            cfg.Remote.Host,
			TimeoutSeconds:  cfg.Remote.TimeoutSeconds,
			PropagateDelete: cfg.Remote.PropagateDelete,
			LocalDir:        cfg.Remote.LocalDir,
		},
	}
	if out.Remote.TimeoutSeconds <= 0 {
		out.Remote.TimeoutSeconds = 15
	}
	for _, f := range cfg.Files {
		out.Files = append(out.Files, fileTOML{Local: f.Local, Remote: f.Remote})
	}
	data, err := toml.Marshal(&out)
	if err != nil {
		return &Error{Msg: fmt.Sprintf("config: cannot encode .mdsync.toml: %v", err)}
	}
	path := filepath.Join(workspace, ".mdsync.toml")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return &Error{Msg: fmt.Sprintf("config: cannot write %s: %v", path, err)}
	}
	return nil
}

// ResolveLocal returns an absolute local path for a file entry.
func (c *Config) ResolveLocal(local string) string {
	if filepath.IsAbs(local) {
		return filepath.Clean(local)
	}
	return filepath.Clean(filepath.Join(c.Workspace, local))
}
