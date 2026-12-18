package netguard

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

type fakeResolver map[string][]string

func (r fakeResolver) LookupNetIP(_ context.Context, _ string, host string) ([]netip.Addr, error) {
	ips, ok := r[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	out := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		out = append(out, netip.MustParseAddr(ip))
	}
	return out, nil
}

// recordingDial records addresses and fails every dial after recording, so no
// test opens a socket.
type recordingDial struct{ addrs []string }

var errDialed = errors.New("dialed")

func (d *recordingDial) dial(_ context.Context, _, addr string) (net.Conn, error) {
	d.addrs = append(d.addrs, addr)
	return nil, errDialed
}

func TestDialerDialsOnlyAllowedAddresses(t *testing.T) {
	resolver := fakeResolver{
		"rebind.example.com": {"127.0.0.1"},
		"mixed.example.com":  {"169.254.169.254", "93.184.216.34"},
		"public.example.com": {"93.184.216.34"},
	}
	tests := []struct {
		name      string
		addr      string
		wantDials []string
		blocked   bool
	}{
		{"name resolving to loopback is never dialed", "rebind.example.com:443", nil, true},
		{"blocked answers are skipped", "mixed.example.com:443", []string{"93.184.216.34:443"}, false},
		{"public answer is dialed by address", "public.example.com:80", []string{"93.184.216.34:80"}, false},
		{"ip literal skips the resolver", "[::1]:80", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &recordingDial{}
			d := NewDialer(mustParse(t, Config{}), resolver, rec.dial)
			_, err := d.DialContext(context.Background(), "tcp", tt.addr)
			if IsBlocked(err) != tt.blocked {
				t.Fatalf("DialContext(%s) error = %v, want blocked=%v", tt.addr, err, tt.blocked)
			}
			if !tt.blocked && !errors.Is(err, errDialed) {
				t.Fatalf("DialContext(%s) error = %v, want the dial error", tt.addr, err)
			}
			if len(rec.addrs) != len(tt.wantDials) {
				t.Fatalf("dialed %v, want %v", rec.addrs, tt.wantDials)
			}
			for i := range rec.addrs {
				if rec.addrs[i] != tt.wantDials[i] {
					t.Fatalf("dialed %v, want %v", rec.addrs, tt.wantDials)
				}
			}
		})
	}
}

func TestDialerReportsResolveErrors(t *testing.T) {
	d := NewDialer(mustParse(t, Config{}), fakeResolver{}, (&recordingDial{}).dial)
	if _, err := d.DialContext(context.Background(), "tcp", "missing.example.com:443"); err == nil || IsBlocked(err) {
		t.Fatalf("error = %v, want a resolve error", err)
	}
	if _, err := d.DialContext(context.Background(), "tcp", "no-port"); err == nil {
		t.Fatal("want an error for an address without a port")
	}
}

func TestIPNetwork(t *testing.T) {
	for network, want := range map[string]string{"tcp": "ip", "tcp4": "ip4", "tcp6": "ip6", "udp4": "ip4"} {
		if got := ipNetwork(network); got != want {
			t.Errorf("ipNetwork(%s) = %s, want %s", network, got, want)
		}
	}
}

func TestRoundTripperChecksHostBeforeSending(t *testing.T) {
	sent := 0
	next := roundTripperFunc(func(*http.Request) (*http.Response, error) {
		sent++
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})
	rt := RoundTripper(mustParse(t, Config{AllowedHosts: "api.example.com"}), next)

	blockedReq, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://other.example.com/x", nil)
	blockedResp, err := rt.RoundTrip(blockedReq)
	if blockedResp != nil {
		_ = blockedResp.Body.Close()
	}
	if !IsBlocked(err) {
		t.Fatalf("error = %v, want blocked", err)
	}
	okReq, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://api.example.com/x", nil)
	resp, err := rt.RoundTrip(okReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if sent != 1 {
		t.Errorf("sent %d requests, want only the allowed one", sent)
	}
}

func TestRoundTripperChecksSchemeBeforeSending(t *testing.T) {
	sent := 0
	next := roundTripperFunc(func(*http.Request) (*http.Response, error) {
		sent++
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})
	rt := RoundTripper(mustParse(t, Config{}), next)

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://api.example.com/x", nil)
	resp, err := rt.RoundTrip(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !IsBlocked(err) || !strings.Contains(err.Error(), "use https") {
		t.Fatalf("error = %v, want an http refusal", err)
	}
	if sent != 0 {
		t.Errorf("sent %d requests, want none", sent)
	}
}

func TestTrustProxyLetsOnlyTheChosenProxyThrough(t *testing.T) {
	rec := &recordingDial{}
	d := NewDialer(mustParse(t, Config{}), fakeResolver{"localhost": {"127.0.0.1"}}, rec.dial)
	proxyURL, _ := url.Parse("http://127.0.0.1:3128")
	proxy := d.TrustProxy(func(*http.Request) (*url.URL, error) { return proxyURL, nil })
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://api.example.com", nil)

	if _, err := d.DialContext(context.Background(), "tcp", "127.0.0.1:3128"); !IsBlocked(err) {
		t.Fatalf("before the transport picks it, the proxy address is checked: %v", err)
	}
	if u, err := proxy(req); err != nil || u != proxyURL {
		t.Fatalf("proxy() = %v, %v", u, err)
	}
	if _, err := d.DialContext(context.Background(), "tcp", "127.0.0.1:3128"); !errors.Is(err, errDialed) {
		t.Fatalf("dial to the chosen proxy = %v, want it dialed", err)
	}
	for _, other := range []string{"localhost:3128", "127.0.0.1:3129"} {
		if _, err := d.DialContext(context.Background(), "tcp", other); !IsBlocked(err) {
			t.Errorf("dial %s = %v, want blocked", other, err)
		}
	}
	if d.TrustProxy(nil) != nil {
		t.Error("no proxy func must stay nil")
	}
}

func TestProxyAddrDefaultsPortByScheme(t *testing.T) {
	for raw, want := range map[string]string{
		"http://proxy":          "proxy:80",
		"https://proxy":         "proxy:443",
		"socks5://proxy":        "proxy:1080",
		"http://[::1]:8080":     "[::1]:8080",
		"http://10.0.0.1:3128/": "10.0.0.1:3128",
	} {
		u, _ := url.Parse(raw)
		if got := proxyAddr(u); got != want {
			t.Errorf("proxyAddr(%s) = %s, want %s", raw, got, want)
		}
	}
}
