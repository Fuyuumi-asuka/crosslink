package netutil

import (
	"net"
	"testing"
)

func TestParseTarget(t *testing.T) {
	t.Helper()
	cases := []struct {
		in, user, host, port string
	}{
		{"192.168.1.8", "", "192.168.1.8", ""},
		{"alice@192.168.1.8", "alice", "192.168.1.8", ""},
		{"alice@192.168.1.8:2222", "alice", "192.168.1.8", "2222"},
		{"localhost", "", "localhost", ""},
		{"[::1]", "", "::1", ""},
		{"bob@[::1]:22", "bob", "::1", "22"},
	}
	for _, c := range cases {
		got, err := ParseTarget(c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if got.User != c.user || got.Host != c.host || got.Port != c.port {
			t.Fatalf("%s: got %+v want user=%s host=%s port=%s", c.in, got, c.user, c.host, c.port)
		}
	}
}

func TestClassifyPrivateAndPublic(t *testing.T) {
	lookup := func(host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("8.8.8.8")}, nil
	}
	cases := []struct {
		host    string
		allow   bool
		class   Class
		useLook bool
	}{
		{"127.0.0.1", true, ClassLoopback, false},
		{"localhost", true, ClassLoopback, false},
		{"::1", true, ClassLoopback, false},
		{"10.0.0.5", true, ClassRFC1918, false},
		{"192.168.1.8", true, ClassRFC1918, false},
		{"172.16.9.1", true, ClassRFC1918, false},
		{"100.64.1.2", true, ClassCGNAT, false},
		{"8.8.8.8", false, ClassPublic, false},
		{"1.1.1.1", false, ClassPublic, false},
		{"example.com", false, ClassPublic, true},
	}
	for _, c := range cases {
		var look LookupIPFunc
		if c.useLook {
			look = lookup
		}
		ok, class, _, err := ClassifyHost(c.host, look)
		if err != nil {
			t.Fatalf("%s: %v", c.host, err)
		}
		if ok != c.allow || class != c.class {
			t.Fatalf("%s: ok=%v class=%s want ok=%v class=%s", c.host, ok, class, c.allow, c.class)
		}
	}
}
