package netguard

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
)

func mustParse(t *testing.T, c Config) *Policy {
	t.Helper()
	p, err := Parse(c)
	if err != nil {
		t.Fatalf("Parse(%+v): %v", c, err)
	}
	return p
}

func TestParseRejectsInvalidEntries(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want string
	}{
		{"port in host", Config{AllowedHosts: "api.example.com:443"}, "allowed_hosts"},
		{"scheme", Config{AllowedHosts: "https://api.example.com"}, "allowed_hosts"},
		{"path", Config{DeniedHosts: "example.com/admin"}, "denied_hosts"},
		{"nested wildcard", Config{AllowedHosts: "*.*.example.com"}, "allowed_hosts"},
		{"bare wildcard", Config{AllowedHosts: "*"}, "allowed_hosts"},
		{"bad cidr", Config{DeniedHosts: "10.0.0.0/33"}, "denied_hosts"},
		{"empty label", Config{AllowedHosts: "api..example.com"}, "allowed_hosts"},
		{"leading hyphen", Config{AllowedHosts: "-api.example.com"}, "allowed_hosts"},
		{"hostname as internal network", Config{AllowedInternalNetworks: "localhost"}, "allowed_internal_networks"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.cfg)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Parse(%+v) error = %v, want one naming %s", tt.cfg, err, tt.want)
			}
		})
	}
}

func TestParseAcceptsListsWithMixedSeparators(t *testing.T) {
	p := mustParse(t, Config{
		AllowedHosts:            "API.example.com., *.example.org\n10.20.0.0/16 192.0.2.7 2001:db8::/32",
		DeniedHosts:             "",
		AllowedInternalNetworks: " 127.0.0.1 , ::1 ",
	})
	if len(p.allowed.names) != 1 || len(p.allowed.wildcards) != 1 || len(p.allowed.networks) != 3 || len(p.internal) != 2 {
		t.Errorf("parsed policy = %+v", p)
	}
}

func TestCheckIPBuiltinDenyList(t *testing.T) {
	open := mustParse(t, Config{})
	tests := []struct {
		ip     string
		reason string
	}{
		{"127.0.0.1", "loopback"},
		{"127.255.0.9", "loopback"},
		{"::1", "loopback"},
		{"::ffff:127.0.0.1", "loopback"},
		{"64:ff9b::7f00:1", "loopback"},
		{"0.0.0.0", "unspecified"},
		{"::", "unspecified"},
		{"169.254.169.254", "metadata"},
		{"::ffff:169.254.169.254", "metadata"},
		{"fe80::1%eth0", "link-local"},
		{"fd00:ec2::254", "metadata"},
		{"100.100.100.200", "metadata"},
		{"224.0.0.1", "multicast"},
		{"ff02::1", "multicast"},
		{"255.255.255.255", "broadcast"},
	}
	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			err := open.CheckIP("upstream.example.com", netip.MustParseAddr(tt.ip))
			if !errors.Is(err, ErrBlocked) || !strings.Contains(err.Error(), tt.reason) {
				t.Fatalf("CheckIP(%s) = %v, want blocked (%s)", tt.ip, err, tt.reason)
			}
			if strings.Contains(err.Error(), strings.Split(tt.ip, "%")[0]) {
				t.Errorf("error %q must not reveal the resolved address", err)
			}
		})
	}
}

func TestCheckIPPublicAndPrivateAddressesPassByDefault(t *testing.T) {
	open := mustParse(t, Config{})
	for _, ip := range []string{"93.184.216.34", "10.1.2.3", "192.168.0.10", "2606:2800:220:1::1"} {
		if err := open.CheckIP("api.example.com", netip.MustParseAddr(ip)); err != nil {
			t.Errorf("CheckIP(%s) = %v, want allowed", ip, err)
		}
	}
}

func TestPolicyRules(t *testing.T) {
	p := mustParse(t, Config{
		AllowedHosts:            "api.example.com, *.example.org, 10.20.0.0/16, 127.0.0.1",
		DeniedHosts:             "secret.example.org, 10.20.9.0/24",
		AllowedInternalNetworks: "127.0.0.1/32",
	})
	tests := []struct {
		name    string
		host    string
		ip      string
		allowed bool
	}{
		{"exact host", "api.example.com", "93.184.216.34", true},
		{"exact host is case and dot insensitive", "API.Example.com.", "93.184.216.34", true},
		{"subdomain wildcard", "a.b.example.org", "93.184.216.34", true},
		{"wildcard excludes apex", "example.org", "93.184.216.34", false},
		{"suffix is not a subdomain", "evilexample.org", "93.184.216.34", false},
		{"allowed network", "internal.corp", "10.20.1.5", true},
		{"denied network beats allowed network", "internal.corp", "10.20.9.5", false},
		{"denied host beats wildcard", "secret.example.org", "93.184.216.34", false},
		{"unlisted host", "other.example.net", "93.184.216.34", false},
		{"allowed host resolving to metadata", "api.example.com", "169.254.169.254", false},
		{"exempted loopback in allow-list", "localhost", "127.0.0.1", true},
		{"loopback outside the exemption", "localhost", "127.0.0.2", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := p.CheckIP(tt.host, netip.MustParseAddr(tt.ip))
			if (err == nil) != tt.allowed {
				t.Fatalf("CheckIP(%s, %s) = %v, want allowed=%v", tt.host, tt.ip, err, tt.allowed)
			}
		})
	}
}

func TestCheckHost(t *testing.T) {
	namesOnly := mustParse(t, Config{AllowedHosts: "api.example.com", DeniedHosts: "*.internal.example.com"})
	withNetworks := mustParse(t, Config{AllowedHosts: "10.0.0.0/8"})
	open := mustParse(t, Config{})
	tests := []struct {
		name    string
		policy  *Policy
		host    string
		allowed bool
	}{
		{"listed name", namesOnly, "api.example.com", true},
		{"unlisted name", namesOnly, "example.com", false},
		{"built-in metadata name", open, "metadata.google.internal", false},
		{"denied wildcard", namesOnly, "a.internal.example.com", false},
		{"ip literal is checked as an address", open, "169.254.169.254", false},
		{"bracketed ipv6 literal", open, "[::1]", false},
		{"names defer to the resolved address when networks are listed", withNetworks, "db.corp", true},
		{"ip literal outside the allowed networks", withNetworks, "192.0.2.1", false},
		{"any public name without an allow-list", open, "example.com", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.policy.CheckHost(tt.host)
			if (err == nil) != tt.allowed {
				t.Fatalf("CheckHost(%s) = %v, want allowed=%v", tt.host, err, tt.allowed)
			}
		})
	}
}

func TestLoadFailsClosedOnInvalidConfig(t *testing.T) {
	env := map[string]string{EnvAllowedHosts: "https://api.example.com"}
	p := Load(func(k string) string { return env[k] })
	if p.Err() == nil || !strings.Contains(p.Err().Error(), "plugin.yesoreyeram-entire-datasource") {
		t.Fatalf("Err() = %v, want a config error naming the grafana.ini section", p.Err())
	}
	if p.CheckHost("api.example.com") == nil || p.CheckIP("api.example.com", netip.MustParseAddr("93.184.216.34")) == nil {
		t.Error("an invalid policy must refuse every target")
	}
}

func TestLoadReadsGrafanaPluginEnv(t *testing.T) {
	env := map[string]string{
		EnvAllowedHosts:            "api.example.com",
		EnvDeniedHosts:             "10.0.0.0/8",
		EnvAllowedInternalNetworks: "127.0.0.1",
	}
	p := Load(func(k string) string { return env[k] })
	if p.Err() != nil {
		t.Fatal(p.Err())
	}
	if p.CheckHost("example.com") == nil {
		t.Error("allowed_hosts not applied")
	}
	if p.CheckIP("api.example.com", netip.MustParseAddr("10.1.1.1")) == nil {
		t.Error("denied_hosts not applied")
	}
	if err := p.CheckIP("api.example.com", netip.MustParseAddr("127.0.0.1")); err != nil {
		t.Errorf("allowed_internal_networks not applied: %v", err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add("api.example.com, *.example.org", "10.0.0.0/8", "127.0.0.1")
	f.Add("[::1]", "fe80::1%eth0", "::/0")
	f.Add("*.", "a..b", "300.1.1.1")
	f.Fuzz(func(t *testing.T, allowed, denied, internal string) {
		p, err := Parse(Config{AllowedHosts: allowed, DeniedHosts: denied, AllowedInternalNetworks: internal})
		if err != nil {
			return
		}
		// A parsed policy must never panic and always refuses metadata unless exempted.
		_ = p.CheckHost(allowed)
		meta := netip.MustParseAddr("169.254.169.254")
		if err := p.CheckIP("x", meta); err == nil && !exempted(p, meta) {
			t.Fatalf("metadata address allowed by %q / %q / %q", allowed, denied, internal)
		}
	})
}

func exempted(p *Policy, ip netip.Addr) bool {
	for _, n := range p.internal {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// SEC-FR-02: https always, http only when the admin allows it.
func TestCheckScheme(t *testing.T) {
	httpsOnly := mustParse(t, Config{})
	allowHTTP := mustParse(t, Config{AllowHTTP: true})
	tests := []struct {
		name   string
		policy *Policy
		scheme string
		want   string // "" means allowed
	}{
		{"https by default", httpsOnly, "https", ""},
		{"upper-case https", httpsOnly, "HTTPS", ""},
		{"http by default", httpsOnly, "http", "plain http is not allowed"},
		{"http when allowed", allowHTTP, "http", ""},
		{"https when http is allowed", allowHTTP, "https", ""},
		{"ftp even when http is allowed", allowHTTP, "ftp", `scheme "ftp" is not allowed`},
		{"empty scheme", allowHTTP, "", `scheme "" is not allowed`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.policy.CheckScheme("API.example.com", tt.scheme)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("CheckScheme(%q) = %v, want allowed", tt.scheme, err)
				}
				return
			}
			if !IsBlocked(err) || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), `"api.example.com"`) {
				t.Fatalf("CheckScheme(%q) = %v, want a refusal naming the host and %q", tt.scheme, err, tt.want)
			}
		})
	}
}

func TestLoadAllowHTTP(t *testing.T) {
	tests := []struct {
		value     string
		allowHTTP bool
		invalid   bool
	}{
		{"", false, false},
		{"false", false, false},
		{" true ", true, false},
		{"1", true, false},
		{"yes", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			p := Load(func(k string) string {
				if k == EnvAllowHTTP {
					return tt.value
				}
				return ""
			})
			if tt.invalid {
				if p.Err() == nil || !strings.Contains(p.Err().Error(), "allow_http") {
					t.Fatalf("Err() = %v, want an allow_http config error", p.Err())
				}
				if err := p.CheckScheme("api.example.com", "https"); err == nil {
					t.Error("an invalid policy must refuse every request")
				}
				return
			}
			if p.Err() != nil {
				t.Fatalf("Err() = %v", p.Err())
			}
			if got := p.CheckScheme("api.example.com", "http") == nil; got != tt.allowHTTP {
				t.Errorf("http allowed = %v, want %v", got, tt.allowHTTP)
			}
		})
	}
}

func TestRefusalsNameTheirRule(t *testing.T) {
	p := mustParse(t, Config{AllowedHosts: "api.example.com, 10.0.0.0/8", DeniedHosts: "bad.example.com"})
	httpsOnly := mustParse(t, Config{})
	tests := []struct {
		name  string
		check func() error
		host  string
		rule  Rule
	}{
		{"denied name", func() error { return p.CheckHost("Bad.Example.com.") }, "bad.example.com", RuleDeniedHost},
		{"metadata name", func() error { return p.CheckHost("metadata.google.internal") }, "metadata.google.internal", RuleDeniedHost},
		{"name outside the allow-list", func() error {
			return mustParse(t, Config{AllowedHosts: "api.example.com"}).CheckHost("other.example.com")
		}, "other.example.com", RuleNotAllowed},
		{"address outside the allow-list", func() error { return p.CheckIP("other.example.com", netip.MustParseAddr("192.0.2.1")) }, "other.example.com", RuleNotAllowed},
		{"internal address", func() error { return p.CheckIP("api.example.com", netip.MustParseAddr("169.254.169.254")) }, "api.example.com", RuleInternalAddress},
		{"plain http", func() error { return httpsOnly.CheckScheme("api.example.com", "http") }, "api.example.com", RuleScheme},
		{"other scheme", func() error { return httpsOnly.CheckScheme("api.example.com", "ftp") }, "api.example.com", RuleScheme},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.check()
			b, ok := AsBlocked(err)
			if !ok {
				t.Fatalf("error = %v, want a *BlockedError", err)
			}
			if b.Host != tt.host || b.Rule != tt.rule {
				t.Errorf("refusal = {%q %q}, want {%q %q}", b.Host, b.Rule, tt.host, tt.rule)
			}
			if !errors.Is(err, ErrBlocked) || !IsBlocked(err) {
				t.Errorf("refusal %v does not wrap ErrBlocked", err)
			}
		})
	}
}

func TestBlockedErrorNeverNamesTheResolvedAddress(t *testing.T) {
	err := mustParse(t, Config{}).CheckIP("db.internal.example.com", netip.MustParseAddr("127.0.0.1"))
	if strings.Contains(err.Error(), "127.0.0.1") || !strings.Contains(err.Error(), "db.internal.example.com") {
		t.Errorf("error = %q, want the host and not the address", err)
	}
}

func TestAsBlockedIgnoresOtherErrors(t *testing.T) {
	if _, ok := AsBlocked(errors.New("dial tcp: connection refused")); ok {
		t.Error("AsBlocked matched an error that is not a refusal")
	}
	if _, ok := AsBlocked(nil); ok {
		t.Error("AsBlocked matched nil")
	}
}
