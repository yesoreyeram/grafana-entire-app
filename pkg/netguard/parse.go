package netguard

import (
	"fmt"
	"net/netip"
	"strings"
)

// maxHostLength is the longest DNS name (RFC 1035).
const maxHostLength = 253

// parseHostList parses hostnames, *.wildcards, IP addresses and CIDR ranges.
func parseHostList(s string) (hostList, error) {
	l := hostList{names: map[string]bool{}}
	for _, entry := range splitList(s) {
		entry = normalizeHost(entry)
		switch {
		case strings.Contains(entry, "/"):
			n, err := netip.ParsePrefix(entry)
			if err != nil {
				return hostList{}, fmt.Errorf("%q is not a valid CIDR range", entry)
			}
			l.networks = append(l.networks, n.Masked())
		case isIP(entry):
			ip, _ := parseIP(entry)
			l.networks = append(l.networks, netip.PrefixFrom(ip.Unmap(), ip.Unmap().BitLen()))
		case strings.HasPrefix(entry, "*."):
			name := strings.TrimPrefix(entry, "*.")
			if err := validateHostname(name); err != nil {
				return hostList{}, fmt.Errorf("%q: %w", entry, err)
			}
			l.wildcards = append(l.wildcards, "."+name)
		default:
			if err := validateHostname(entry); err != nil {
				return hostList{}, fmt.Errorf("%q: %w", entry, err)
			}
			l.names[entry] = true
		}
	}
	return l, nil
}

// parseNetworks parses a list of CIDR ranges or single addresses.
func parseNetworks(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, entry := range splitList(s) {
		if ip, ok := parseIP(normalizeHost(entry)); ok {
			out = append(out, netip.PrefixFrom(ip.Unmap(), ip.Unmap().BitLen()))
			continue
		}
		n, err := netip.ParsePrefix(entry)
		if err != nil {
			return nil, fmt.Errorf("%q is not a valid CIDR range", entry)
		}
		out = append(out, n.Masked())
	}
	return out, nil
}

// validateHostname accepts DNS names: dot-separated labels of letters, digits
// and inner hyphens. Ports, paths, schemes and nested wildcards are refused
// rather than silently matching nothing.
func validateHostname(name string) error {
	if name == "" || len(name) > maxHostLength {
		return fmt.Errorf("not a valid hostname")
	}
	for label := range strings.SplitSeq(name, ".") {
		if !validLabel(label) {
			return fmt.Errorf("not a valid hostname (use a name like api.example.com, *.example.com or a CIDR range)")
		}
	}
	return nil
}

func validLabel(label string) bool {
	if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for _, r := range label {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

func isIP(s string) bool {
	_, ok := parseIP(s)
	return ok
}

func splitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
}
