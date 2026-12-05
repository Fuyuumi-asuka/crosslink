package doctor

import (
	"runtime"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Fuyuumi-asuka/crosslink/internal/exitcode"
	"github.com/Fuyuumi-asuka/crosslink/internal/key"
	"github.com/Fuyuumi-asuka/crosslink/internal/sshconfig"
	"github.com/Fuyuumi-asuka/crosslink/internal/sshd"
)

type Status string

const (
	OK      Status = "ok"
	Fail    Status = "fail"
	Skipped Status = "skipped"
)

type Check struct {
	Name   string
	Status Status
	Reason string
}

func (c Check) Line() string {
	return fmt.Sprintf("%-8s %-18s %s", c.Status, c.Name, c.Reason)
}

type Env struct {
	Home           string
	GOOS           string
	ProgramData    string
	LookPath       func(string) (string, error)
	RunSSH         func(args ...string) (out string, err error)
	DialTimeout    func(network, addr string, d time.Duration) error
	ServiceState   func(name string) (running bool, reason string, err error)
	ReadACL        func(path string) (ok bool, reason string, err error)
	IsAdmin        func() bool
	Stdout         io.Writer
	Stderr         io.Writer
	ConnectTimeout time.Duration
	// ConfigFile, if set (sshlink doctor --home), is passed to ssh as -F so
	// the probe reads that config instead of the process user's ~/.ssh/config.
	ConfigFile string
}

func (e *Env) out() io.Writer {
	if e.Stdout == nil {
		return io.Discard
	}
	return e.Stdout
}

func Run(e *Env, hostAlias string) (checks []Check, code int) {
	checks = append(checks, checkSSHClient(e))
	checks = append(checks, checkKey(e))
	if hostAlias != "" {
		checks = append(checks, checkPort(e, hostAlias))
		checks = append(checks, checkAuth(e, hostAlias))
	} else {
		checks = append(checks, Check{Name: "port-22", Status: Skipped, Reason: "no --host given"})
		checks = append(checks, Check{Name: "ssh-auth", Status: Skipped, Reason: "no --host given"})
	}
	if e.GOOS == "windows" {
		checks = append(checks, checkWindowsSSHD(e)...)
	} else {
		checks = append(checks, Check{Name: "windows-sshd", Status: Skipped, Reason: "not running on Windows"})
	}
	code = exitcode.OK
	for _, c := range checks {
		fmt.Fprintln(e.out(), c.Line())
		if c.Status == Fail {
			code = exitcode.Connect
		}
	}
	return checks, code
}

func checkSSHClient(e *Env) Check {
	look := e.LookPath
	if look == nil {
		return Check{Name: "ssh-client", Status: Fail, Reason: "no LookPath configured"}
	}
	p, err := look("ssh")
	if err != nil || p == "" {
		return Check{Name: "ssh-client", Status: Fail, Reason: "ssh client not found on PATH. Next: install OpenSSH client and re-run sshlink doctor."}
	}
	return Check{Name: "ssh-client", Status: OK, Reason: p}
}

func checkKey(e *Env) Check {
	path := key.PrivatePath(e.Home)
	st, err := os.Stat(path)
	if err != nil {
		return Check{Name: "sshlink-key", Status: Fail, Reason: fmt.Sprintf("%s is missing. Next: run sshlink init on this machine.", path)}
	}
	if e.GOOS == "windows" {
		if e.ReadACL == nil {
			return Check{Name: "sshlink-key", Status: OK, Reason: path + " exists (ACL reader not available)"}
		}
		ok, reason, err := e.ReadACL(path)
		if err != nil {
			return Check{Name: "sshlink-key", Status: Fail, Reason: err.Error()}
		}
		if !ok {
			return Check{Name: "sshlink-key", Status: Fail, Reason: reason + ". Next: restrict the ACL on the dedicated private key so only the current user can read it."}
		}
		return Check{Name: "sshlink-key", Status: OK, Reason: path + " " + reason}
	}
	if runtime.GOOS == "windows" {
		// Windows reports 0666 for writable files and cannot express POSIX modes.
		return Check{Name: "sshlink-key", Status: OK, Reason: path + " exists (POSIX mode check does not apply on Windows)"}
	}
	perm := st.Mode().Perm()
	if perm&0o077 != 0 {
		return Check{Name: "sshlink-key", Status: Fail, Reason: fmt.Sprintf("%s mode is %04o, want 0600. Next: chmod 600 %s", path, perm, path)}
	}
	return Check{Name: "sshlink-key", Status: OK, Reason: fmt.Sprintf("%s mode 0%o", path, perm)}
}

func checkPort(e *Env, alias string) Check {
	host, port := alias, "22"
	if h, ok, err := sshconfig.Lookup(sshconfig.Path(e.Home), alias); err == nil && ok {
		if h.HostName != "" {
			host = h.HostName
		}
		if h.Port != "" {
			port = h.Port
		}
	}
	addr := host + ":" + port
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		addr = "[" + host + "]:" + port
	}
	if err := sshd.PortOpen(e.DialTimeout, addr, 3*time.Second); err != nil {
		return Check{Name: "port-22", Status: Fail, Reason: fmt.Sprintf("%s not reachable: %v. Next: start sshd on the target, or check the address and firewall.", addr, err)}
	}
	return Check{Name: "port-22", Status: OK, Reason: addr + " reachable"}
}

func checkAuth(e *Env, alias string) Check {
	if e.RunSSH == nil {
		return Check{Name: "ssh-auth", Status: Fail, Reason: "no ssh runner configured"}
	}
	timeout := e.ConnectTimeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	args := []string{
		"-o", "BatchMode=yes",
		"-o", fmt.Sprintf("ConnectTimeout=%d", int(timeout.Seconds())),
		"-o", "IdentitiesOnly=yes",
	}
	if e.ConfigFile != "" {
		args = append([]string{"-F", e.ConfigFile}, args...)
	}
	args = append(args, alias, sshd.RemoteProbeCommand)
	out, err := e.RunSSH(args...)
	if err != nil {
		msg := strings.TrimSpace(out + " " + err.Error())
		return Check{Name: "ssh-auth", Status: Fail, Reason: fmt.Sprintf("ssh -o BatchMode=yes %s %s failed: %s. Next: on the target run sshlink join with this machine's pair code from sshlink init.", alias, sshd.RemoteProbeCommand, msg)}
	}
	return Check{Name: "ssh-auth", Status: OK, Reason: fmt.Sprintf("ssh -o BatchMode=yes %s %s exited 0", alias, sshd.RemoteProbeCommand)}
}

func checkWindowsSSHD(e *Env) []Check {
	var out []Check
	if e.ServiceState != nil {
		running, reason, err := e.ServiceState("sshd")
		if err != nil {
			out = append(out, Check{Name: "sshd-service", Status: Fail, Reason: err.Error()})
		} else if !running {
			out = append(out, Check{Name: "sshd-service", Status: Fail, Reason: reason + ". Next: Start-Service sshd (as Administrator)."})
		} else {
			out = append(out, Check{Name: "sshd-service", Status: OK, Reason: reason})
		}
	} else {
		out = append(out, Check{Name: "sshd-service", Status: Skipped, Reason: "service query not available"})
	}
	path := sshd.AdminKeysPath(e.ProgramData)
	if !sshd.KeysFileExists(path) {
		out = append(out, Check{Name: "admin-keys", Status: Fail, Reason: path + " is missing. Next: run sshlink join <pair code> as Administrator."})
		out = append(out, Check{Name: "admin-keys-acl", Status: Skipped, Reason: "keys file is missing"})
		return out
	}
	out = append(out, Check{Name: "admin-keys", Status: OK, Reason: path + " exists"})
	if e.ReadACL == nil {
		out = append(out, Check{Name: "admin-keys-acl", Status: Skipped, Reason: "ACL reader not available"})
		return out
	}
	ok, reason, err := e.ReadACL(path)
	if err != nil {
		out = append(out, Check{Name: "admin-keys-acl", Status: Fail, Reason: err.Error()})
	} else if !ok {
		out = append(out, Check{Name: "admin-keys-acl", Status: Fail, Reason: reason + `. Next: icacls "` + path + `" /inheritance:r /grant Administrators:F /grant SYSTEM:F`})
	} else {
		out = append(out, Check{Name: "admin-keys-acl", Status: OK, Reason: reason})
	}
	return out
}
