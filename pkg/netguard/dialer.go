package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
)

// Resolver looks up a host's addresses; *net.Resolver implements it.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// DialFunc dials an address, like (*net.Dialer).DialContext.
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// Dialer resolves the host itself and dials only addresses the policy allows,
// so the address checked is the address connected to: a DNS answer that
// changes between check and dial (rebinding) can't slip through.
type Dialer struct {
	policy   *Policy
	resolver Resolver
	dial     DialFunc
	proxies  sync.Map // "host:port" of proxies the transport chose; see TrustProxy
}

// NewDialer wraps dial, which receives literal IP addresses only, or the
// address of a proxy chosen through TrustProxy.
func NewDialer(policy *Policy, resolver Resolver, dial DialFunc) *Dialer {
	return &Dialer{policy: policy, resolver: resolver, dial: dial}
}

// ProxyFunc picks a request's proxy, like http.Transport.Proxy.
type ProxyFunc func(*http.Request) (*url.URL, error)

// TrustProxy wraps a transport's Proxy func so the dialer may connect to the
// proxies it returns, which often listen on loopback. They come from the
// Grafana server's environment (HTTP_PROXY, HTTPS_PROXY), set by its admin.
// A proxied request's target is resolved by the proxy, so only the hostname
// check in RoundTripper applies to it. Trust is keyed by the exact address
// the transport dials, so a manifest naming the proxy by another name or by
// IP literal is still checked.
func (d *Dialer) TrustProxy(proxy ProxyFunc) ProxyFunc {
	if proxy == nil {
		return nil
	}
	return func(req *http.Request) (*url.URL, error) {
		u, err := proxy(req)
		if err == nil && u != nil {
			d.proxies.Store(proxyAddr(u), true)
		}
		return u, err
	}
}

// proxyAddr is the address http.Transport dials for a proxy URL.
func proxyAddr(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443", "socks5": "1080", "socks5h": "1080"}[u.Scheme]
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// DialContext tries each allowed address of the host in order.
func (d *Dialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if _, ok := d.proxies.Load(addr); ok {
		return d.dial(ctx, network, addr)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", addr, err)
	}
	ips, err := d.lookup(ctx, network, host)
	if err != nil {
		return nil, err
	}
	var refused, dialErr error
	for _, ip := range ips {
		if err := d.policy.CheckIP(host, ip); err != nil {
			refused = err
			continue
		}
		conn, err := d.dial(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		dialErr = err
	}
	if dialErr != nil {
		return nil, dialErr
	}
	return nil, refused
}

func (d *Dialer) lookup(ctx context.Context, network, host string) ([]netip.Addr, error) {
	if ip, ok := parseIP(normalizeHost(host)); ok {
		return []netip.Addr{ip}, nil
	}
	ips, err := d.resolver.LookupNetIP(ctx, ipNetwork(network), host)
	if err != nil {
		return nil, fmt.Errorf("resolving %s: %w", host, err)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("resolving %s: no addresses", host)
	}
	return ips, nil
}

// ipNetwork maps a dial network (tcp, tcp4, tcp6) to a lookup network.
func ipNetwork(network string) string {
	switch network {
	case "tcp4", "udp4":
		return "ip4"
	case "tcp6", "udp6":
		return "ip6"
	default:
		return "ip"
	}
}

// RoundTripper checks each request's hostname and scheme before passing it
// on. Every redirect is a new request, so it is checked too. Through an HTTP or
// SOCKS proxy only these checks apply, as the proxy resolves the name.
func RoundTripper(policy *Policy, next http.RoundTripper) http.RoundTripper {
	return roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		host := req.URL.Hostname()
		if err := policy.CheckHost(host); err != nil {
			return nil, err
		}
		if err := policy.CheckScheme(host, req.URL.Scheme); err != nil {
			return nil, err
		}
		return next.RoundTrip(req)
	})
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// IsBlocked reports whether err is a policy refusal.
func IsBlocked(err error) bool { return errors.Is(err, ErrBlocked) }
