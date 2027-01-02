package sqlconn

import (
	"net"
	"strings"
	"testing"
)

// FuzzCheckHost checks that an accepted host is exactly one host: no
// scheme, path, credentials, port, separators or whitespace that a driver
// could read as more options or a different server.
func FuzzCheckHost(f *testing.F) {
	for _, seed := range []string{"db.internal", "10.0.0.1", "2001:db8::1", "[::1]", "db:5432", "postgres://x", "a,b", "a b", "db_1.", "fe80::1%eth0", ""} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, host string) {
		if checkHost(host) != nil {
			return
		}
		if strings.ContainsAny(host, "/?#@,;=[]% \t\r\n\x00") {
			t.Fatalf("accepted host %q with a separator or whitespace", host)
		}
		if net.ParseIP(host) == nil && strings.Contains(host, ":") {
			t.Fatalf("accepted host %q with a port", host)
		}
	})
}
