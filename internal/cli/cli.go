package cli

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Fuyuumi-asuka/crosslink/internal/authkeys"
	"github.com/Fuyuumi-asuka/crosslink/internal/doctor"
	"github.com/Fuyuumi-asuka/crosslink/internal/exitcode"
	"github.com/Fuyuumi-asuka/crosslink/internal/key"
	"github.com/Fuyuumi-asuka/crosslink/internal/netutil"
	"github.com/Fuyuumi-asuka/crosslink/internal/paircode"
	"github.com/Fuyuumi-asuka/crosslink/internal/sshconfig"
	"github.com/Fuyuumi-asuka/crosslink/internal/sshd"
)

const Version = "0.1.0"

const usage = `sshlink 0.1.0 — set up SSH key login between two machines

Usage:
  sshlink init [--dry-run] [--home <dir>]
  sshlink join <pair-code> [--dry-run] [--home <dir>]
  sshlink connect <address> --as <alias> [--port <n>] [--user <name>] [--allow-public] [--dry-run] [--home <dir>]
  sshlink disconnect <alias> [--dry-run] [--home <dir>]
  sshlink unjoin [--dry-run] [--home <dir>]
  sshlink doctor [--host <alias>] [--home <dir>]
  sshlink version
  sshlink help

Exit codes:
  0  success
  1  usage
  3  connection or authentication failed (including OpenSSH zip SHA256 mismatch)
  4  configuration or permission error
  5  needs a person (install/start sshd, or elevate on Windows)

sshlink uses only ~/.ssh/sshlink_ed25519. It does not read, change, or overwrite
id_rsa, id_ed25519, or any other existing user key. It does not change passwords,
create accounts, or edit sudoers.
`

type Runtime struct {
	Args           []string
	Home           string
	User           string
	GOOS           string
	ProgramData    string
	ProgramFiles   string
	Stdout         io.Writer
	Stderr         io.Writer
	Now            func() time.Time
	Hostname       func() (string, error)
	LookPath       func(string) (string, error)
	Run            func(name string, args ...string) (out string, err error)
	DialTimeout    func(network, addr string, d time.Duration) error
	LookupIP       netutil.LookupIPFunc
	IsAdmin        func() bool
	Download       sshd.DownloadFunc
	ServiceState   func(name string) (running bool, reason string, err error)
	ReadACL        func(path string) (ok bool, reason string, err error)
	ConnectTimeout time.Duration
	SkipEnsureSSHD bool // tests: don't try to start sshd during join
}

func Defaults() *Runtime {
	home, _ := os.UserHomeDir()
	u := ""
	if cu, err := user.Current(); err == nil {
		u = cu.Username
	}
	timeout := 10 * time.Second
	return &Runtime{
		Home:           home,
		User:           u,
		GOOS:           runtime.GOOS,
		ProgramData:    os.Getenv("ProgramData"),
		ProgramFiles:   os.Getenv("ProgramFiles"),
		Stdout:         os.Stdout,
		Stderr:         os.Stderr,
		Now:            time.Now,
		Hostname:       os.Hostname,
		LookPath:       exec.LookPath,
		ConnectTimeout: timeout,
		Run: func(name string, args ...string) (string, error) {
			cmd := exec.Command(name, args...)
			out, err := cmd.CombinedOutput()
			return string(out), err
		},
		DialTimeout: func(network, addr string, d time.Duration) error {
			c, err := net.DialTimeout(network, addr, d)
			if err != nil {
				return err
			}
			return c.Close()
		},
		IsAdmin: func() bool {
			if runtime.GOOS != "windows" {
				return false
			}
			// net session only succeeds for administrators.
			cmd := exec.Command("net", "session")
			return cmd.Run() == nil
		},
		ReadACL:      sshd.DefaultReadACL,
		ServiceState: sshd.DefaultServiceState,
	}
}

func Main(rt *Runtime) int {
	if rt.Stdout == nil {
		rt.Stdout = io.Discard
	}
	if rt.Stderr == nil {
		rt.Stderr = io.Discard
	}
	if rt.Now == nil {
		rt.Now = time.Now
	}
	if rt.Hostname == nil {
		rt.Hostname = os.Hostname
	}
	if rt.ConnectTimeout == 0 {
		rt.ConnectTimeout = 10 * time.Second
	}
	if len(rt.Args) == 0 {
		fmt.Fprint(rt.Stderr, usage)
		return exitcode.Usage
	}
	args := rt.Args
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprint(rt.Stdout, usage)
		return exitcode.OK
	case "version", "-v", "--version":
		fmt.Fprintf(rt.Stdout, "sshlink %s\n", Version)
		return exitcode.OK
	case "init":
		return wrap("init", rt, cmdInit)
	case "join":
		return wrap("join", rt, cmdJoin)
	case "connect":
		return wrap("connect", rt, cmdConnect)
	case "disconnect":
		return wrap("disconnect", rt, cmdDisconnect)
	case "unjoin":
		return wrap("unjoin", rt, cmdUnjoin)
	case "doctor":
		return wrap("doctor", rt, cmdDoctor)
	default:
		fmt.Fprintf(rt.Stderr, "sshlink: unknown command %q. Try sshlink help.\n", args[0])
		return exitcode.Usage
	}
}

type cmdFunc func(rt *Runtime, flags *flags) int

func wrap(name string, rt *Runtime, fn cmdFunc) int {
	f, err := parseFlags(name, rt.Args[1:], rt)
	if err != nil {
		fmt.Fprintf(rt.Stderr, "sshlink: %s: %v\n", name, err)
		return exitcode.Usage
	}
	return fn(rt, f)
}

type flags struct {
	DryRun      bool
	AllowPublic bool
	Public      bool
	Home        string
	HomeSet     bool // true when --home was passed on the command line
	As          string
	User        string
	Host        string
	Port        string
	Rest        []string
}

func parseFlags(cmd string, args []string, rt *Runtime) (*flags, error) {
	f := &flags{Home: rt.Home}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--dry-run":
			f.DryRun = true
		case "--allow-public":
			f.AllowPublic = true
		case "--public":
			f.Public = true
		case "--home":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("--home needs a directory")
			}
			i++
			f.Home = args[i]
			f.HomeSet = true
		case "--as":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("--as needs an alias")
			}
			i++
			f.As = args[i]
		case "--user":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("--user needs a username")
			}
			i++
			f.User = args[i]
		case "--host":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("--host needs an alias")
			}
			i++
			f.Host = args[i]
		case "--port":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("--port needs a port number")
			}
			i++
			f.Port = args[i]
			if !isPort(f.Port) {
				return nil, fmt.Errorf("--port must be a number from 1 to 65535, got %s", f.Port)
			}
		case "--help", "-h":
			return nil, fmt.Errorf("see sshlink help")
		default:
			if strings.HasPrefix(a, "-") {
				return nil, fmt.Errorf("unknown flag %s", a)
			}
			f.Rest = append(f.Rest, a)
		}
	}
	if f.Home != "" {
		rt.Home = f.Home
	}
	_ = cmd
	return f, nil
}

func cmdInit(rt *Runtime, f *flags) int {
	if f.Public {
		fmt.Fprintln(rt.Stderr, "sshlink: init refuses --public. sshlink does not open a machine to the public internet. There is no public mode.")
		return exitcode.Usage
	}
	if len(f.Rest) != 0 {
		fmt.Fprintf(rt.Stderr, "sshlink: init does not take arguments (got %q)\n", strings.Join(f.Rest, " "))
		return exitcode.Usage
	}
	k, _, err := key.LoadOrCreate(rt.Home, f.DryRun, rt.Stdout)
	if err != nil {
		return fail(rt, exitcode.Config, "init", "", "create or load the dedicated key", err, "check that %s is writable", key.Dir(rt.Home))
	}
	host, err := rt.Hostname()
	if err != nil || host == "" {
		host = "unknown"
	}
	pc, err := paircode.New(key.AuthorizedPublicLine(k), host, rt.Now())
	if err != nil {
		return fail(rt, exitcode.Config, "init", host, "build the pair code", err, "re-run sshlink init")
	}
	code, err := paircode.Encode(pc)
	if err != nil {
		return fail(rt, exitcode.Config, "init", host, "encode the pair code", err, "re-run sshlink init")
	}
	fmt.Fprintln(rt.Stdout, "pair code (give this to the other machine for `sshlink join`):")
	fmt.Fprintln(rt.Stdout, code)
	return exitcode.OK
}

func cmdJoin(rt *Runtime, f *flags) int {
	if len(f.Rest) != 1 {
		fmt.Fprintln(rt.Stderr, "sshlink: join needs exactly one pair code. Usage: sshlink join <pair-code>")
		return exitcode.Usage
	}
	code, err := paircode.Decode(f.Rest[0])
	if err != nil {
		return fail(rt, exitcode.Usage, "join", "", "parse the pair code", err, "paste the code printed by sshlink init, with no extra spaces")
	}
	pub, err := key.ParsePublicLine(code.Pubkey)
	if err != nil {
		return fail(rt, exitcode.Usage, "join", code.Hostname, "parse the public key in the pair code", err, "re-run sshlink init on the other machine")
	}
	fp := key.Fingerprint(pub)
	fmt.Fprintf(rt.Stdout, "peer: %s\n", code.Hostname)
	fmt.Fprintf(rt.Stdout, "fingerprint: %s\n", fp)
	comment := authkeys.Comment(code.Hostname, fp)
	isAdmin := rt.IsAdmin != nil && rt.IsAdmin()
	path := authkeys.PathFor(rt.Home, rt.GOOS, rt.ProgramData, isAdmin)
	if _, err := authkeys.Ensure(path, strings.TrimSpace(code.Pubkey), comment, f.DryRun, rt.Stdout); err != nil {
		return fail(rt, exitcode.Config, "join", code.Hostname, "write authorized_keys", err, "check permissions on %s", path)
	}
	if rt.GOOS == "windows" && isAdmin {
		if err := sshd.RestrictAdminKeysACL(sshdEnv(rt), path, f.DryRun); err != nil {
			return fail(rt, exitcode.Config, "join", code.Hostname, "set ACL on administrators_authorized_keys", err, `run as Administrator: icacls "%s" /inheritance:r /grant Administrators:F /grant SYSTEM:F`, path)
		}
	}
	if !rt.SkipEnsureSSHD {
		if err := sshd.EnsureServer(sshdEnv(rt), f.DryRun); err != nil {
			code := sshd.ExitCode(err)
			fmt.Fprintf(rt.Stderr, "sshlink: join: ensure sshd: %v\n", err)
			return code
		}
	}
	return exitcode.OK
}

func cmdConnect(rt *Runtime, f *flags) int {
	if len(f.Rest) != 1 {
		fmt.Fprintln(rt.Stderr, "sshlink: connect needs an address and --as <alias>. Usage: sshlink connect <address> --as <alias>")
		return exitcode.Usage
	}
	if f.As == "" {
		fmt.Fprintln(rt.Stderr, "sshlink: connect needs --as <alias>")
		return exitcode.Usage
	}
	if strings.ContainsAny(f.As, " \t\n") {
		fmt.Fprintln(rt.Stderr, "sshlink: --as alias must not contain whitespace")
		return exitcode.Usage
	}
	t, err := netutil.ParseTarget(f.Rest[0])
	if err != nil {
		return fail(rt, exitcode.Usage, "connect", f.Rest[0], "parse the address", err, "use host, user@host, or host:port")
	}
	if t.User == "" {
		if f.User != "" {
			t.User = f.User
		} else {
			t.User = rt.User
		}
	} else if f.User != "" && f.User != t.User {
		fmt.Fprintf(rt.Stderr, "sshlink: connect: --user %s conflicts with user %s in the address\n", f.User, t.User)
		return exitcode.Usage
	}
	if f.Port != "" {
		if t.Port != "" && t.Port != f.Port {
			fmt.Fprintf(rt.Stderr, "sshlink: connect: --port %s conflicts with port %s in the address\n", f.Port, t.Port)
			return exitcode.Usage
		}
		t.Port = f.Port
	}
	ok, class, detail, err := netutil.ClassifyHost(t.Host, rt.LookupIP)
	if err != nil {
		if !f.AllowPublic {
			fmt.Fprintf(rt.Stderr, "sshlink: connect could not resolve %s (%v). Re-run with --allow-public if you really want to.\n", t.Host, err)
			return exitcode.Usage
		}
		fmt.Fprintf(rt.Stderr, "warning: could not resolve %s (%v); proceeding because --allow-public was set\n", t.Host, err)
	} else if !ok {
		if !f.AllowPublic {
			fmt.Fprintf(rt.Stderr, "sshlink: connect refuses public address %s (%s). Re-run with --allow-public if you really want to. sshlink will print a warning if you do.\n", t.Host, detail)
			return exitcode.Usage
		}
		fmt.Fprintf(rt.Stderr, "warning: %s is a public address; proceeding because --allow-public was set\n", t.Host)
	} else {
		fmt.Fprintf(rt.Stdout, "address %s\n", detail)
	}
	_ = class
	cfgPath := sshconfig.Path(rt.Home)
	idFile := key.PrivatePath(rt.Home)
	if _, err := os.Stat(idFile); err != nil {
		return fail(rt, exitcode.Config, "connect", t.Host, "find the dedicated key", err, "run sshlink init on this machine first")
	}
	if f.DryRun {
		fmt.Fprintf(rt.Stdout, "dry-run: would probe %s with ssh -o BatchMode=yes -o ConnectTimeout=%d -o IdentitiesOnly=yes -i %s %s, then write Host %q to %s if the probe succeeds\n", t.UserHost(), int(rt.ConnectTimeout.Seconds()), idFile, sshd.RemoteProbeCommand, f.As, cfgPath)
		_, _ = sshconfig.Upsert(cfgPath, f.As, t.Host, t.User, identityForConfig(rt.Home, f.HomeSet), t.Port, true, rt.Stdout)
		return exitcode.OK
	}
	if err := probe(rt, t, idFile); err != nil {
		return fail(rt, exitcode.Connect, "connect", t.UserHost(), "ssh probe (BatchMode, IdentitiesOnly, dedicated key)", err, "on the remote machine run sshlink join with this machine's pair code from sshlink init; no ssh config was written")
	}
	fmt.Fprintf(rt.Stdout, "probe ok: %s\n", t.UserHost())
	if _, err := sshconfig.Upsert(cfgPath, f.As, t.Host, t.User, identityForConfig(rt.Home, f.HomeSet), t.Port, false, rt.Stdout); err != nil {
		return fail(rt, exitcode.Config, "connect", t.Host, "write ~/.ssh/config", err, "check permissions on %s", cfgPath)
	}
	fmt.Fprintf(rt.Stdout, "you can now run: ssh %s\n", f.As)
	return exitcode.OK
}

func tildeIdentity() string {
	return "~/.ssh/" + key.FileName
}

// identityForConfig is the IdentityFile written into ssh config.
// Without --home it stays ~/.ssh/sshlink_ed25519. With --home it is the
// dedicated key under that directory (absolute, so ssh can find it).
func identityForConfig(home string, homeSet bool) string {
	if !homeSet {
		return tildeIdentity()
	}
	p := key.PrivatePath(home)
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

func probe(rt *Runtime, t netutil.Target, idFile string) error {
	sshBin, err := look(rt, "ssh")
	if err != nil {
		return fmt.Errorf("ssh client not found on PATH")
	}
	args := []string{
		"-o", "BatchMode=yes",
		"-o", fmt.Sprintf("ConnectTimeout=%d", int(rt.ConnectTimeout.Seconds())),
		"-o", "IdentitiesOnly=yes",
		"-o", "IdentityFile=" + idFile,
		"-o", "PreferredAuthentications=publickey",
		"-o", "StrictHostKeyChecking=accept-new",
		"-p", or22(t.Port),
		t.User + "@" + t.Host,
		sshd.RemoteProbeCommand,
	}
	out, err := rt.Run(sshBin, args...)
	if err != nil {
		msg := strings.TrimSpace(out)
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s", msg)
	}
	return nil
}

func or22(port string) string {
	if port == "" {
		return "22"
	}
	return port
}

func cmdDisconnect(rt *Runtime, f *flags) int {
	if len(f.Rest) != 1 {
		fmt.Fprintln(rt.Stderr, "sshlink: disconnect needs an alias. Usage: sshlink disconnect <alias>")
		return exitcode.Usage
	}
	_, err := sshconfig.Remove(sshconfig.Path(rt.Home), f.Rest[0], f.DryRun, rt.Stdout)
	if err != nil {
		return fail(rt, exitcode.Config, "disconnect", f.Rest[0], "edit ~/.ssh/config", err, "check permissions on %s", sshconfig.Path(rt.Home))
	}
	return exitcode.OK
}

func cmdUnjoin(rt *Runtime, f *flags) int {
	if len(f.Rest) != 0 {
		fmt.Fprintf(rt.Stderr, "sshlink: unjoin does not take arguments (got %q)\n", strings.Join(f.Rest, " "))
		return exitcode.Usage
	}
	isAdmin := rt.IsAdmin != nil && rt.IsAdmin()
	path := authkeys.PathFor(rt.Home, rt.GOOS, rt.ProgramData, isAdmin)
	_, err := authkeys.RemoveSSHLink(path, f.DryRun, rt.Stdout)
	if err != nil {
		return fail(rt, exitcode.Config, "unjoin", "", "edit authorized_keys", err, "check permissions on %s", path)
	}
	return exitcode.OK
}

func cmdDoctor(rt *Runtime, f *flags) int {
	env := &doctor.Env{
		Home:           rt.Home,
		GOOS:           rt.GOOS,
		ProgramData:    rt.ProgramData,
		LookPath:       rt.LookPath,
		DialTimeout:    rt.DialTimeout,
		ServiceState:   rt.ServiceState,
		ReadACL:        rt.ReadACL,
		IsAdmin:        rt.IsAdmin,
		Stdout:         rt.Stdout,
		Stderr:         rt.Stderr,
		ConnectTimeout: rt.ConnectTimeout,
	}
	if f.HomeSet {
		env.ConfigFile = sshconfig.Path(rt.Home)
	}
	if rt.Run != nil {
		env.RunSSH = func(args ...string) (string, error) {
			bin, err := look(rt, "ssh")
			if err != nil {
				return "", err
			}
			return rt.Run(bin, args...)
		}
	}
	_, code := doctor.Run(env, f.Host)
	return code
}

func sshdEnv(rt *Runtime) *sshd.Env {
	return &sshd.Env{
		GOOS:         rt.GOOS,
		ProgramFiles: rt.ProgramFiles,
		ProgramData:  rt.ProgramData,
		IsAdmin:      rt.IsAdmin,
		LookPath:     rt.LookPath,
		Run:          rt.Run,
		Download:     rt.Download,
		DialTimeout:  rt.DialTimeout,
		Stdout:       rt.Stdout,
		Stderr:       rt.Stderr,
	}
}

func isPort(s string) bool {
	if s == "" {
		return false
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
		if n > 65535 {
			return false
		}
	}
	return n >= 1
}

func look(rt *Runtime, name string) (string, error) {
	if rt.LookPath == nil {
		return "", fmt.Errorf("%s: no LookPath", name)
	}
	return rt.LookPath(name)
}

func fail(rt *Runtime, code int, step, machine, what string, err error, next string, nextArgs ...any) int {
	var b strings.Builder
	fmt.Fprintf(&b, "sshlink: %s failed", step)
	if machine != "" {
		fmt.Fprintf(&b, " on %s", machine)
	}
	fmt.Fprintf(&b, " while trying to %s: %v.", what, err)
	if next != "" {
		fmt.Fprintf(&b, " Next: "+next+".", nextArgs...)
	}
	fmt.Fprintln(rt.Stderr, b.String())
	return code
}

func IsNeedHuman(err error) bool {
	var n sshd.NeedHumanError
	return errors.As(err, &n)
}
