// Package cli is the mdsync command-line entry point.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/config"
	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/exitcode"
	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/history"
	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/state"
	syncer "github.com/Fuyuumi-asuka/crosslink/internal/mdsync/sync"
	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/transport"
)

// Streams can be overridden in tests.
var (
	Stdout io.Writer = os.Stdout
	Stderr io.Writer = os.Stderr
)

const usage = `mdsync — sync listed Markdown files between two machines (content-level 3-way merge).

Usage:
  mdsync [-C <dir>] init <host>:<path> [--file <local-path>]
  mdsync [-C <dir>] status
  mdsync [-C <dir>] sync [--dry-run] [--push] [--pull] [--allow-delete]
  mdsync [-C <dir>] log [--limit 10]
  mdsync [-C <dir>] rollback <rev> [--file <path>]
  mdsync [-C <dir>] daemon --every 30m
  mdsync [-C <dir>] clean --conflicts --older-than 30d

Global options:
  -C, --dir <dir>          workspace containing .mdsync.toml
  --local-remote <dir>     treat the remote as this local directory (overrides config)

sync in 0.1 runs a real sync by default; --dry-run previews only.

Exit codes: 0 ok, 1 usage, 3 transport (no files touched), 4 config, 5 content
conflict (.conflict- file written) or needs a human (pending delete not
propagated, or plain sync reported dirty-rollback). Exit 2 is not used.
If a run has both a conflict and a needs-human situation, the process exits 5.

History optionally uses system git; if git is not installed, mdsync keeps
snapshot history under .mdsync/history/. System ssh is still required when
[remote].kind is ssh (Windows remotes also need sftp).
`

// Main runs the CLI and returns a process exit code.
func Main(args []string) int {
	if code, err := run(args); err != nil {
		fmt.Fprintln(Stderr, err.Error())
		if code == 0 {
			code = exitcode.Usage
		}
		return code
	} else {
		return code
	}
}

type globalOpts struct {
	Dir         string
	LocalRemote string
}

func run(args []string) (int, error) {
	g, rest, err := parseGlobal(args)
	if err != nil {
		return exitcode.Usage, err
	}
	if len(rest) == 0 || rest[0] == "-h" || rest[0] == "--help" || rest[0] == "help" {
		fmt.Fprint(Stdout, usage)
		return exitcode.OK, nil
	}
	if rest[0] == "version" || rest[0] == "--version" {
		fmt.Fprintln(Stdout, "mdsync 0.1.2")
		return exitcode.OK, nil
	}
	cmd := rest[0]
	cargs := rest[1:]
	switch cmd {
	case "init":
		return cmdInit(g, cargs)
	case "status":
		return cmdStatus(g, cargs)
	case "sync":
		return cmdSync(g, cargs)
	case "log":
		return cmdLog(g, cargs)
	case "rollback":
		return cmdRollback(g, cargs)
	case "daemon":
		return cmdDaemon(g, cargs)
	case "clean":
		return cmdClean(g, cargs)
	default:
		return exitcode.Usage, fmt.Errorf("unknown command %q; run mdsync --help", cmd)
	}
}

func parseGlobal(args []string) (globalOpts, []string, error) {
	var g globalOpts
	i := 0
	for i < len(args) {
		a := args[i]
		switch {
		case a == "-C" || a == "--dir":
			if i+1 >= len(args) {
				return g, nil, fmt.Errorf("%s requires a directory", a)
			}
			g.Dir = args[i+1]
			i += 2
		case strings.HasPrefix(a, "--dir="):
			g.Dir = strings.TrimPrefix(a, "--dir=")
			i++
		case strings.HasPrefix(a, "-C"):
			if a == "-C" {
				return g, nil, fmt.Errorf("-C requires a directory")
			}
			g.Dir = strings.TrimPrefix(a, "-C")
			i++
		case a == "--local-remote":
			if i+1 >= len(args) {
				return g, nil, fmt.Errorf("--local-remote requires a directory")
			}
			g.LocalRemote = args[i+1]
			i += 2
		case strings.HasPrefix(a, "--local-remote="):
			g.LocalRemote = strings.TrimPrefix(a, "--local-remote=")
			i++
		case a == "-h" || a == "--help":
			return g, []string{"help"}, nil
		default:
			return g, args[i:], nil
		}
	}
	return g, nil, nil
}

func workspace(g globalOpts) (string, error) {
	start := g.Dir
	if start == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", &config.Error{Msg: fmt.Sprintf("config: cannot read working directory: %v", err)}
		}
		start = wd
	}
	abs, err := filepath.Abs(start)
	if err != nil {
		return "", &config.Error{Msg: fmt.Sprintf("config: invalid workspace %q: %v", start, err)}
	}
	return abs, nil
}

func loadCfg(g globalOpts) (*config.Config, error) {
	start := g.Dir
	if start == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, &config.Error{Msg: fmt.Sprintf("config: cannot read working directory: %v", err)}
		}
		start = wd
	}
	ws, err := config.FindWorkspace(start)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(ws)
	if err != nil {
		return nil, err
	}
	if g.LocalRemote != "" {
		cfg.Remote.Kind = config.KindLocal
		cfg.Remote.LocalDir = g.LocalRemote
	}
	return cfg, nil
}

func transports(cfg *config.Config) (local, remote transport.Transport) {
	local = transport.NewLocal("", "local")
	if cfg.UsesLocalTransport() {
		remote = transport.NewLocal(cfg.Remote.LocalDir, "remote")
		return
	}
	remote = transport.NewSSH(cfg.Remote.Host, cfg.Remote.TimeoutSeconds)
	return
}

func classifyErr(err error) int {
	if err == nil {
		return exitcode.OK
	}
	var ce *config.Error
	if errors.As(err, &ce) {
		return exitcode.Config
	}
	var he *history.Error
	if errors.As(err, &he) {
		return exitcode.Config
	}
	if transport.IsUnreachable(err) {
		return exitcode.Transport
	}
	var te *transport.Error
	if errors.As(err, &te) && te.Fatal {
		return exitcode.Transport
	}
	return exitcode.Usage
}

func cmdInit(g globalOpts, args []string) (int, error) {
	file := ""
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--file":
			if i+1 >= len(args) {
				return exitcode.Usage, fmt.Errorf("init --file requires a path")
			}
			file = args[i+1]
			i++
		case strings.HasPrefix(a, "--file="):
			file = strings.TrimPrefix(a, "--file=")
		case strings.HasPrefix(a, "-"):
			return exitcode.Usage, fmt.Errorf("init: unknown option %s", a)
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) != 1 {
		return exitcode.Usage, fmt.Errorf("usage: mdsync init <host>:<path> [--file <local-path>]")
	}
	spec := pos[0]
	host, remotePath, ok := splitHostPath(spec)
	if !ok {
		return exitcode.Usage, fmt.Errorf("init: expected <host>:<path>, got %q", spec)
	}
	ws, err := workspace(g)
	if err != nil {
		return exitcode.Config, err
	}
	if st, err := os.Stat(filepath.Join(ws, ".mdsync.toml")); err == nil && !st.IsDir() {
		return exitcode.Usage, fmt.Errorf("init: %s already exists; edit it by hand or remove it first", filepath.Join(ws, ".mdsync.toml"))
	}
	localPath := file
	if localPath == "" {
		localPath = filepath.Join(ws, filepath.Base(strings.ReplaceAll(remotePath, `\`, "/")))
	}
	cfg := &config.Config{
		Workspace: ws,
		Remote: config.Remote{
			TimeoutSeconds: 15,
		},
		Files: []config.File{{Local: localPath, Remote: remotePath}},
	}
	if strings.EqualFold(host, "local") || host == "" {
		cfg.Remote.Kind = config.KindLocal
	} else {
		cfg.Remote.Kind = config.KindSSH
		cfg.Remote.Host = host
	}
	if err := config.WriteTOML(ws, cfg); err != nil {
		return exitcode.Config, err
	}
	if err := state.EnsureLayout(ws); err != nil {
		return exitcode.Config, err
	}
	fmt.Fprintf(Stdout, "wrote %s\n", filepath.Join(ws, ".mdsync.toml"))
	return exitcode.OK, nil
}

func splitHostPath(spec string) (host, path string, ok bool) {
	i := strings.Index(spec, ":")
	if i <= 0 || i == len(spec)-1 {
		return "", "", false
	}
	return spec[:i], spec[i+1:], true
}

func cmdStatus(g globalOpts, args []string) (int, error) {
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			return exitcode.Usage, fmt.Errorf("status: unknown option %s", a)
		}
	}
	cfg, err := loadCfg(g)
	if err != nil {
		return classifyErr(err), err
	}
	loc, rem := transports(cfg)
	eng := &syncer.Engine{Cfg: cfg, Local: loc, Remote: rem}
	plans, err := eng.PlanAll(syncer.Options{})
	if err != nil {
		return classifyErr(err), err
	}
	for _, p := range plans {
		fmt.Fprintln(Stdout, syncer.FormatStatusLine(p))
	}
	// status itself succeeds if it could compute rows, even when a later sync
	// would conflict or need a human.
	if c := syncer.ExitCode(plans); c == exitcode.Config || c == exitcode.Transport {
		return c, nil
	}
	return exitcode.OK, nil
}

func cmdSync(g globalOpts, args []string) (int, error) {
	var opts syncer.Options
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--dry-run":
			opts.DryRun = true
		case "--push":
			opts.Push = true
		case "--pull":
			opts.Pull = true
		case "--allow-delete":
			opts.AllowDelete = true
		case "-h", "--help":
			fmt.Fprint(Stdout, usage)
			return exitcode.OK, nil
		default:
			return exitcode.Usage, fmt.Errorf("sync: unknown option %s", a)
		}
	}
	if opts.Push && opts.Pull {
		return exitcode.Usage, fmt.Errorf("sync: use only one of --push or --pull")
	}
	return runSync(g, opts, false)
}

func runSync(g globalOpts, opts syncer.Options, daemon bool) (int, error) {
	cfg, err := loadCfg(g)
	if err != nil {
		return classifyErr(err), err
	}
	loc, rem := transports(cfg)
	eng := &syncer.Engine{Cfg: cfg, Local: loc, Remote: rem}
	plans, err := eng.PlanAll(opts)
	if err != nil {
		code := classifyErr(err)
		if code == exitcode.Usage && transport.IsUnreachable(err) {
			code = exitcode.Transport
		}
		if transport.IsUnreachable(err) {
			code = exitcode.Transport
		}
		return code, err
	}
	if err := eng.Apply(plans, opts); err != nil {
		if transport.IsUnreachable(err) {
			return exitcode.Transport, err
		}
		return classifyErr(err), err
	}
	for _, p := range plans {
		if p.ConfigErr != "" {
			fmt.Fprintln(Stderr, p.ConfigErr)
			continue
		}
		if opts.DryRun && p.Action != "no-op" && p.Action != "skip" {
			fmt.Fprintf(Stdout, "dry-run %-16s  %s\n", p.Action, p.Message)
			continue
		}
		if p.Message != "" {
			fmt.Fprintln(Stdout, p.Message)
		}
	}
	return syncer.ExitCode(plans), nil
}

func cmdLog(g globalOpts, args []string) (int, error) {
	limit := 10
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--limit":
			if i+1 >= len(args) {
				return exitcode.Usage, fmt.Errorf("log --limit requires a number")
			}
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n <= 0 {
				return exitcode.Usage, fmt.Errorf("log --limit must be a positive integer")
			}
			limit = n
			i++
		case strings.HasPrefix(a, "--limit="):
			n, err := strconv.Atoi(strings.TrimPrefix(a, "--limit="))
			if err != nil || n <= 0 {
				return exitcode.Usage, fmt.Errorf("log --limit must be a positive integer")
			}
			limit = n
		default:
			return exitcode.Usage, fmt.Errorf("log: unknown option %s", a)
		}
	}
	cfg, err := loadCfg(g)
	if err != nil {
		return classifyErr(err), err
	}
	h, err := history.Open(cfg.Workspace)
	if err != nil {
		return classifyErr(err), err
	}
	out, err := h.Log(limit)
	if err != nil {
		return exitcode.Config, err
	}
	fmt.Fprint(Stdout, out)
	return exitcode.OK, nil
}

func cmdRollback(g globalOpts, args []string) (int, error) {
	file := ""
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--file":
			if i+1 >= len(args) {
				return exitcode.Usage, fmt.Errorf("rollback --file requires a path")
			}
			file = args[i+1]
			i++
		case strings.HasPrefix(a, "--file="):
			file = strings.TrimPrefix(a, "--file=")
		case strings.HasPrefix(a, "-"):
			return exitcode.Usage, fmt.Errorf("rollback: unknown option %s", a)
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) != 1 {
		return exitcode.Usage, fmt.Errorf("usage: mdsync rollback <rev> [--file <path>]")
	}
	rev := pos[0]
	cfg, err := loadCfg(g)
	if err != nil {
		return classifyErr(err), err
	}
	loc, _ := transports(cfg)
	if err := syncer.Rollback(cfg, loc, rev, file); err != nil {
		return classifyErr(err), err
	}
	fmt.Fprintf(Stdout, "rolled back local file(s) to %s; remote and base were not changed. This file is marked dirty-rollback. Next: sync --push to push the rolled-back content, or sync --pull to abandon the rollback.\n", rev)
	return exitcode.OK, nil
}

func cmdDaemon(g globalOpts, args []string) (int, error) {
	every := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--every":
			if i+1 >= len(args) {
				return exitcode.Usage, fmt.Errorf("daemon --every requires a duration (e.g. 30m)")
			}
			every = args[i+1]
			i++
		case strings.HasPrefix(a, "--every="):
			every = strings.TrimPrefix(a, "--every=")
		default:
			return exitcode.Usage, fmt.Errorf("daemon: unknown option %s; usage: mdsync daemon --every 30m", a)
		}
	}
	if every == "" {
		return exitcode.Usage, fmt.Errorf("usage: mdsync daemon --every 30m")
	}
	d, err := ParseDuration(every)
	if err != nil {
		return exitcode.Usage, fmt.Errorf("daemon: %w", err)
	}
	ctxStop := make(chan os.Signal, 1)
	signal.Notify(ctxStop, os.Interrupt, syscall.SIGTERM)
	runOnce := func() int {
		code, err := runSync(g, syncer.Options{SkipDirty: true}, true)
		if err != nil {
			fmt.Fprintln(Stderr, err.Error())
		}
		return code
	}
	fmt.Fprintf(Stdout, "mdsync daemon every %s (skipping dirty-rollback files). Press Ctrl+C to stop.\n", d)
	code := runOnce()
	for {
		timer := time.NewTimer(d)
		select {
		case <-ctxStop:
			timer.Stop()
			fmt.Fprintln(Stdout, "mdsync daemon stopped")
			return code, nil
		case <-timer.C:
			code = runOnce()
		}
	}
}

func cmdClean(g globalOpts, args []string) (int, error) {
	conflicts := false
	older := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--conflicts":
			conflicts = true
		case a == "--older-than":
			if i+1 >= len(args) {
				return exitcode.Usage, fmt.Errorf("clean --older-than requires a duration (e.g. 30d)")
			}
			older = args[i+1]
			i++
		case strings.HasPrefix(a, "--older-than="):
			older = strings.TrimPrefix(a, "--older-than=")
		default:
			return exitcode.Usage, fmt.Errorf("clean: unknown option %s; usage: mdsync clean --conflicts --older-than 30d", a)
		}
	}
	if !conflicts || older == "" {
		return exitcode.Usage, fmt.Errorf("usage: mdsync clean --conflicts --older-than 30d")
	}
	d, err := ParseDuration(older)
	if err != nil {
		return exitcode.Usage, fmt.Errorf("clean: %w", err)
	}
	cfg, err := loadCfg(g)
	if err != nil {
		return classifyErr(err), err
	}
	files, err := state.ListConflictFiles(cfg.Workspace)
	if err != nil {
		return exitcode.Config, err
	}
	cutoff := time.Now().Add(-d)
	removed := 0
	for _, p := range files {
		st, err := os.Stat(p)
		if err != nil {
			return exitcode.Config, fmt.Errorf("clean: cannot stat %s: %w", p, err)
		}
		if st.ModTime().Before(cutoff) || st.ModTime().Equal(cutoff) {
			if err := os.Remove(p); err != nil {
				return exitcode.Config, fmt.Errorf("clean: cannot remove %s: %w", p, err)
			}
			fmt.Fprintf(Stdout, "removed %s\n", p)
			removed++
		}
	}
	fmt.Fprintf(Stdout, "clean: removed %d conflict file(s) older than %s\n", removed, older)
	return exitcode.OK, nil
}
