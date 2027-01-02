// Package netguard decides which hosts and addresses connections may call
// (SEC-FR-01). Manifests let users make the Grafana server send requests, so
// every upstream request is checked twice: by hostname before it is sent, and
// by the resolved IP address right before the connection is dialed. Checking
// the address that is actually dialed closes the DNS-rebinding gap, and since
// every redirect is a new request and a new dial, redirects are checked too.
package netguard

import (
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// ErrBlocked is wrapped by every policy refusal.
var ErrBlocked = errors.New("blocked by the Entire host policy")

// Rule names the part of the policy that refused a target (SEC-FR-08). The
// values are stable and few, so they can label metrics.
type Rule string

// The rules a target can be refused by.
const (
	// RuleDeniedHost: the target is in denied_hosts or is a metadata hostname.
	RuleDeniedHost Rule = "denied_host"
	// RuleNotAllowed: allowed_hosts is set and doesn't include the target.
	RuleNotAllowed Rule = "not_allowed"
	// RuleInternalAddress: the target resolves to a built-in denied network
	// (loopback, link-local, metadata, multicast and the like).
	RuleInternalAddress Rule = "internal_address"
	// RuleScheme: the scheme is not https, or http while allow_http is off.
	RuleScheme Rule = "scheme"
)

// BlockedError is a policy refusal. It names the host as the request gave it
// and the rule that refused it, never the address the host resolved to, so
// messages and logs don't map internal DNS names for whoever reads them.
type BlockedError struct {
	Host   string
	Rule   Rule
	reason string
}

func (e *BlockedError) Error() string {
	return fmt.Sprintf("request to %q %s: %s", e.Host, ErrBlocked, e.reason)
}

// Unwrap makes errors.Is(err, ErrBlocked) hold for every refusal.
func (e *BlockedError) Unwrap() error { return ErrBlocked }

// AsBlocked returns the refusal err wraps, if any.
func AsBlocked(err error) (*BlockedError, bool) {
	var b *BlockedError
	ok := errors.As(err, &b)
	return b, ok
}

// Config is the admin's policy, from the plugin's section in grafana.ini.
// Every value is a list separated by commas or whitespace.
type Config struct {
	// AllowedHosts, when set, is the only targets connections may call:
	// hostnames (api.example.com), subdomain wildcards (*.example.com),
	// IP addresses and CIDR ranges (10.20.0.0/16).
	AllowedHosts string
	// DeniedHosts are never called, whatever else allows them. Same syntax.
	DeniedHosts string
	// AllowedInternalNetworks are CIDR ranges exempt from the built-in deny
	// list, e.g. 127.0.0.1/32 for an upstream on the Grafana host in development.
	AllowedInternalNetworks string
	// AllowHTTP lets connections send plain http requests (SEC-FR-02). Off by
	// default: credentials and query results then always travel over TLS.
	AllowHTTP bool
}

// Environment variables Grafana sets from [plugin.yesoreyeram-entire-datasource]:
// each key is passed as GF_PLUGIN_<KEY>.
const (
	EnvAllowedHosts            = "GF_PLUGIN_ALLOWED_HOSTS"
	EnvDeniedHosts             = "GF_PLUGIN_DENIED_HOSTS"
	EnvAllowedInternalNetworks = "GF_PLUGIN_ALLOWED_INTERNAL_NETWORKS"
	EnvAllowHTTP               = "GF_PLUGIN_ALLOW_HTTP"
)

// builtinDenied are never dialed unless AllowedInternalNetworks exempts them:
// they reach the Grafana host itself, its link-local neighbours or cloud
// instance metadata services, which hand out credentials.
var builtinDenied = []namedPrefix{
	{netip.MustParsePrefix("0.0.0.0/8"), "unspecified address"},
	{netip.MustParsePrefix("::/128"), "unspecified address"},
	{netip.MustParsePrefix("127.0.0.0/8"), "loopback address"},
	{netip.MustParsePrefix("::1/128"), "loopback address"},
	{netip.MustParsePrefix("169.254.0.0/16"), "link-local or cloud metadata address"},
	{netip.MustParsePrefix("fe80::/10"), "link-local address"},
	{netip.MustParsePrefix("100.100.100.200/32"), "cloud metadata address"},
	{netip.MustParsePrefix("fd00:ec2::254/128"), "cloud metadata address"},
	{netip.MustParsePrefix("224.0.0.0/4"), "multicast address"},
	{netip.MustParsePrefix("ff00::/8"), "multicast address"},
	{netip.MustParsePrefix("255.255.255.255/32"), "broadcast address"},
}

// builtinDeniedHosts are metadata hostnames, refused even when an HTTP proxy
// resolves names instead of this process.
var builtinDeniedHosts = []string{"metadata.google.internal", "metadata.goog"}

// nat64 is the well-known NAT64 prefix; addresses in it embed an IPv4 address.
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

type namedPrefix struct {
	prefix netip.Prefix
	reason string
}

// hostList is one parsed list of hostnames, wildcards and networks.
type hostList struct {
	names     map[string]bool
	wildcards []string // ".example.com" for *.example.com
	networks  []netip.Prefix
}

// Policy is a parsed Config. A Policy whose config failed to parse refuses
// every target and reports the config error, so a typo never opens the policy.
type Policy struct {
	allowed   hostList
	denied    hostList
	internal  []netip.Prefix
	allowHTTP bool
	err       error
}

// Parse validates a Config.
func Parse(c Config) (*Policy, error) {
	allowed, err := parseHostList(c.AllowedHosts)
	if err != nil {
		return nil, fmt.Errorf("allowed_hosts: %w", err)
	}
	denied, err := parseHostList(c.DeniedHosts)
	if err != nil {
		return nil, fmt.Errorf("denied_hosts: %w", err)
	}
	internal, err := parseNetworks(c.AllowedInternalNetworks)
	if err != nil {
		return nil, fmt.Errorf("allowed_internal_networks: %w", err)
	}
	for _, h := range builtinDeniedHosts {
		denied.names[h] = true
	}
	return &Policy{allowed: allowed, denied: denied, internal: internal, allowHTTP: c.AllowHTTP}, nil
}

// Load reads the policy from the environment Grafana gives the plugin. An
// invalid config yields a Policy that refuses everything (see Err).
func Load(getenv func(string) string) *Policy {
	p, err := parseEnv(getenv)
	if err != nil {
		return &Policy{err: fmt.Errorf("the host policy in [plugin.yesoreyeram-entire-datasource] of Grafana's config is invalid, so no requests are sent: %w", err)}
	}
	return p
}

func parseEnv(getenv func(string) string) (*Policy, error) {
	allowHTTP, err := parseBool(getenv(EnvAllowHTTP))
	if err != nil {
		return nil, fmt.Errorf("allow_http: %w", err)
	}
	return Parse(Config{
		AllowedHosts:            getenv(EnvAllowedHosts),
		DeniedHosts:             getenv(EnvDeniedHosts),
		AllowedInternalNetworks: getenv(EnvAllowedInternalNetworks),
		AllowHTTP:               allowHTTP,
	})
}

// parseBool reads a switch; unset means off.
func parseBool(s string) (bool, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(s)
	if err != nil {
		return false, fmt.Errorf("%q is not true or false", s)
	}
	return b, nil
}

// Err is the config error of a policy that refuses everything, or nil.
func (p *Policy) Err() error { return p.err }

// CheckHost checks a request's hostname before it is sent. Names that need
// resolving are checked again, by address, when the connection is dialed.
func (p *Policy) CheckHost(host string) error {
	if p.err != nil {
		return p.err
	}
	host = normalizeHost(host)
	if ip, ok := parseIP(host); ok {
		return p.CheckIP(host, ip)
	}
	if p.denied.matchesName(host) {
		return blocked(host, RuleDeniedHost, "denied host")
	}
	if p.allowed.empty() || p.allowed.matchesName(host) || len(p.allowed.networks) > 0 {
		// With networks in the allow-list, the resolved address decides.
		return nil
	}
	return blocked(host, RuleNotAllowed, "not in the allowed hosts")
}

// CheckScheme checks a request's URL scheme (SEC-FR-02): https always, http
// only when the admin allows it. Every redirect hop is a new request, so an
// https upstream can't downgrade the connection to http either.
func (p *Policy) CheckScheme(host, scheme string) error {
	if p.err != nil {
		return p.err
	}
	switch strings.ToLower(scheme) {
	case "https":
		return nil
	case "http":
		if p.allowHTTP {
			return nil
		}
		return blocked(normalizeHost(host), RuleScheme, "plain http is not allowed, use https (a Grafana server admin can set allow_http = true)")
	default:
		return blocked(normalizeHost(host), RuleScheme, fmt.Sprintf("scheme %q is not allowed, use https", scheme))
	}
}

// CheckIP checks an address host resolved to, right before it is dialed.
func (p *Policy) CheckIP(host string, ip netip.Addr) error {
	if p.err != nil {
		return p.err
	}
	host = normalizeHost(host)
	if p.denied.matchesName(host) {
		return blocked(host, RuleDeniedHost, "denied host")
	}
	for _, addr := range candidates(ip) {
		if p.denied.matchesNetwork(addr) {
			return blocked(host, RuleDeniedHost, "denied host")
		}
		if reason, ok := p.builtinDenied(addr); ok {
			return blocked(host, RuleInternalAddress, reason)
		}
	}
	if p.allowed.empty() || p.allowed.matchesName(host) || p.allowed.matchesNetwork(ip.Unmap()) {
		return nil
	}
	return blocked(host, RuleNotAllowed, "not in the allowed hosts")
}

func (p *Policy) builtinDenied(ip netip.Addr) (string, bool) {
	for _, n := range p.internal {
		if n.Contains(ip) {
			return "", false
		}
	}
	for _, d := range builtinDenied {
		if d.prefix.Contains(ip) {
			return d.reason, true
		}
	}
	return "", false
}

// candidates is the address and, for IPv4-mapped and NAT64 addresses, the
// IPv4 address it carries, so ::ffff:127.0.0.1 is treated as loopback.
func candidates(ip netip.Addr) []netip.Addr {
	ip = ip.WithZone("")
	out := []netip.Addr{ip}
	if ip.Is4In6() {
		out = append(out, ip.Unmap())
	}
	if nat64.Contains(ip) {
		b := ip.As16()
		out = append(out, netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}))
	}
	return out
}

// blocked describes a refusal without the resolved address.
func blocked(host string, rule Rule, reason string) error {
	return &BlockedError{Host: host, Rule: rule, reason: reason}
}

func (l hostList) empty() bool {
	return len(l.names) == 0 && len(l.wildcards) == 0 && len(l.networks) == 0
}

func (l hostList) matchesName(host string) bool {
	if l.names[host] {
		return true
	}
	for _, suffix := range l.wildcards {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

func (l hostList) matchesNetwork(ip netip.Addr) bool {
	for _, n := range l.networks {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func normalizeHost(host string) string {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	return strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
}

func parseIP(host string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.WithZone(""), true
}
