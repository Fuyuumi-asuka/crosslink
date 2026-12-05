package netutil

import (
	"fmt"
	"net"
	"strings"
)

var (
	rfc1918 = mustCIDRs("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16")
	cgnat   = mustCIDRs("100.64.0.0/10")
	loop4   = mustCIDRs("127.0.0.0/8")
	loop6   = mustCIDRs("::1/128")
)

func mustCIDRs(ss ...string) []*net.IPNet {
	var out []*net.IPNet
	for _, s := range ss {
		_, n, err := net.ParseCIDR(s)
		if err != nil {
			panic(err)
		}
		out = append(out, n)
	}
	return out
}

// Target is a parsed connect address.
type Target struct {
	User string
	Host string
	Port string // empty means 22
}

func (t Target) HostPort() string {
	port := t.Port
	if port == "" {
		port = "22"
	}
	return net.JoinHostPort(t.Host, port)
}

func (t Target) UserHost() string {
	if t.User == "" {
		return t.Host
	}
	return t.User + "@" + t.Host
}

// ParseTarget accepts host, host:port, user@host, user@host:port, and bracketed IPv6 forms.
func ParseTarget(addr string) (Target, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return Target{}, fmt.Errorf("address is empty")
	}
	var t Target
	if at := strings.LastIndex(addr, "@"); at >= 0 {
		t.User = addr[:at]
		addr = addr[at+1:]
		if t.User == "" {
			return Target{}, fmt.Errorf("address %q has an empty user", addr)
		}
	}
	host, port, err := splitHostPort(addr)
	if err != nil {
		return Target{}, err
	}
	t.Host = host
	t.Port = port
	if t.Host == "" {
		return Target{}, fmt.Errorf("address is missing a host")
	}
	return t, nil
}

func splitHostPort(addr string) (host, port string, err error) {
	if strings.HasPrefix(addr, "[") {
		end := strings.LastIndex(addr, "]")
		if end < 0 {
			return "", "", fmt.Errorf("address %q has an unclosed IPv6 bracket", addr)
		}
		host = addr[1:end]
		rest := addr[end+1:]
		if rest == "" {
			return host, "", nil
		}
		if !strings.HasPrefix(rest, ":") {
			return "", "", fmt.Errorf("address %q has unexpected text after the IPv6 host", addr)
		}
		return host, rest[1:], nil
	}
	// Only treat as host:port when the port is numeric and there is a single colon
	// (so bare IPv6 is not split).
	if h, p, err := net.SplitHostPort(addr); err == nil {
		return h, p, nil
	}
	if strings.Count(addr, ":") == 1 {
		i := strings.LastIndex(addr, ":")
		if isAllDigits(addr[i+1:]) {
			return addr[:i], addr[i+1:], nil
		}
	}
	return addr, "", nil
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

type Class string

const (
	ClassLoopback Class = "localhost"
	ClassRFC1918  Class = "RFC1918"
	ClassCGNAT    Class = "100.64.0.0/10"
	ClassPublic   Class = "public"
)

type LookupIPFunc func(host string) ([]net.IP, error)

// ClassifyHost reports whether host is allowed without --allow-public.
// host may be a hostname or an IP. DNS uses lookup, or net.LookupIP if lookup is nil.
func ClassifyHost(host string, lookup LookupIPFunc) (allowed bool, class Class, detail string, err error) {
	if isLocalName(host) {
		return true, ClassLoopback, host + " is localhost", nil
	}
	if ip := net.ParseIP(host); ip != nil {
		return classifyIP(ip)
	}
	if lookup == nil {
		lookup = net.LookupIP
	}
	ips, err := lookup(host)
	if err != nil {
		return false, "", "", fmt.Errorf("resolve %s: %w", host, err)
	}
	if len(ips) == 0 {
		return false, "", "", fmt.Errorf("resolve %s: no addresses", host)
	}
	var last Class
	for _, ip := range ips {
		ok, c, d, err := classifyIP(ip)
		if err != nil {
			return false, "", "", err
		}
		if !ok {
			return false, ClassPublic, fmt.Sprintf("%s resolves to public address %s", host, ip), nil
		}
		last = c
		detail = d
	}
	return true, last, fmt.Sprintf("%s resolves to %s (%s)", host, ips[0], last), nil
}

func isLocalName(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	return h == "localhost" || h == "localhost.localdomain"
}

func classifyIP(ip net.IP) (bool, Class, string, error) {
	if ip == nil {
		return false, "", "", fmt.Errorf("empty IP")
	}
	if inAny(ip, loop4) || inAny(ip, loop6) || ip.IsLoopback() {
		return true, ClassLoopback, ip.String() + " is localhost", nil
	}
	if inAny(ip, rfc1918) {
		return true, ClassRFC1918, ip.String() + " is RFC1918", nil
	}
	if inAny(ip, cgnat) {
		return true, ClassCGNAT, ip.String() + " is in 100.64.0.0/10", nil
	}
	return false, ClassPublic, ip.String() + " is a public address", nil
}

func inAny(ip net.IP, nets []*net.IPNet) bool {
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}
