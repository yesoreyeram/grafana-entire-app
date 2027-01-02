package sqlconn

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

// maxHostLength is the longest DNS name (RFC 1035).
const maxHostLength = 253

// checkHost accepts a DNS name, an IPv4 address or an IPv6 address without
// brackets. Anything else (a URL, host:port, a list of hosts, spaces) is
// refused with a hint, because drivers would read it as extra options or as
// a different host than the one shown in the editor.
func checkHost(host string) error {
	if host == "" {
		return errors.New("host is required: the database server's name or IP address")
	}
	if strings.Contains(host, "://") || strings.ContainsAny(host, "/?#@") {
		return fmt.Errorf("host must be a name or IP address, not a URL: got %q", host)
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" {
			return fmt.Errorf("host must not include an IPv6 zone: got %q", host)
		}
		return nil
	}
	if strings.HasPrefix(host, "[") {
		return fmt.Errorf("host must be an IPv6 address without brackets: got %q", host)
	}
	if strings.Contains(host, ":") {
		return fmt.Errorf("host must not include a port: set it in Port instead (got %q)", host)
	}
	if !isDNSName(host) {
		return fmt.Errorf("host must be a DNS name of letters, digits, hyphens and dots, or an IP address: got %q", host)
	}
	return nil
}

// isDNSName reports whether host is a host name per RFC 1123: dot-separated
// labels of 1 to 63 letters, digits and hyphens that don't start or end with
// a hyphen, at most 253 characters, with an optional trailing dot.
// Underscores are allowed because some internal DNS names use them.
func isDNSName(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if host == "" || len(host) > maxHostLength {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if !isDNSLabel(label) {
			return false
		}
	}
	return true
}

func isDNSLabel(label string) bool {
	if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for _, c := range []byte(label) {
		isAlnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlnum && c != '-' && c != '_' {
			return false
		}
	}
	return true
}
