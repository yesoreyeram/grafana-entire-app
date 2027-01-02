package plugin

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
	"go.opentelemetry.io/otel/trace"
)

// clientConfig is what a connection's HTTP client is built from besides the
// instance settings.
type clientConfig struct {
	timeout  time.Duration
	policy   *netguard.Policy
	resolver netguard.Resolver
	// credentials lists the values a redirect must not carry to another origin
	// (AUTH-NFR-09).
	credentials func() []string
	// redact removes the connection's secrets from what spans record (AUTH-NFR-01).
	redact redactFunc
	// report wraps the outermost transport to log and count host policy
	// refusals (SEC-FR-08); nil reports nothing.
	report func(http.RoundTripper) http.RoundTripper
	// tracer records outgoing-request spans; nil means the plugin's default tracer.
	tracer trace.Tracer
}

// clientOptions turns a connection's instance settings into SDK httpclient
// options (HTTP-NFR-03). Grafana's proxy (secure socks), TLS settings and
// default middlewares (metrics, user agent, error source, response limit) come
// from the SDK; tracing is the SDK's with secrets redacted (AUTH-NFR-01).
// Credentials don't: the manifest decides which auth
// a connection may send, so Grafana's generic basic auth, custom headers and
// forwarded headers are switched off. They would otherwise be added by
// middleware on every hop, redirects to other origins included (AUTH-NFR-02).
//
// The host policy (SEC-FR-01) wraps the dialer, so every connection, redirects
// included, goes only to addresses it allows, and checks each request's
// hostname. With Grafana's secure socks proxy enabled the SDK replaces the
// dialer after ConfigureTransport; the proxy then resolves names and only the
// hostname check applies.
func clientOptions(ctx context.Context, s backend.DataSourceInstanceSettings, cfg clientConfig) (httpclient.Options, error) {
	opts, err := s.HTTPClientOptions(ctx)
	if err != nil {
		return httpclient.Options{}, fmt.Errorf("could not read the connection's HTTP settings: %w", err)
	}
	opts.BasicAuth = nil
	opts.Header = nil
	opts.ForwardHTTPHeaders = false
	opts.Middlewares = middlewares(cfg.tracer, cfg.redact)
	opts.Timeouts = withTimeout(opts.Timeouts, cfg.timeout)
	opts.ConfigureTransport = func(_ httpclient.Options, t *http.Transport) {
		dial := t.DialContext
		if dial == nil {
			dial = (&net.Dialer{}).DialContext
		}
		guard := netguard.NewDialer(cfg.policy, cfg.resolver, dial)
		t.DialContext = guard.DialContext
		t.Proxy = guard.TrustProxy(t.Proxy)
	}
	opts.ConfigureClient = func(_ httpclient.Options, c *http.Client) {
		c.CheckRedirect = redirectPolicy(cfg.credentials, presentsClientCertificate(opts.TLS))
		c.Transport = netguard.RoundTripper(cfg.policy, c.Transport)
		if cfg.report != nil {
			c.Transport = cfg.report(c.Transport)
		}
	}
	return opts, nil
}

// presentsClientCertificate reports whether the SDK's client authenticates
// with a TLS client certificate: it needs both the certificate and its key.
func presentsClientCertificate(t *httpclient.TLSOptions) bool {
	return t != nil && t.ClientCertificate != "" && t.ClientKey != ""
}

// withTimeout copies the SDK timeouts with the connection's request timeout,
// leaving the shared defaults untouched.
func withTimeout(base *httpclient.TimeoutOptions, timeout time.Duration) *httpclient.TimeoutOptions {
	t := httpclient.DefaultTimeoutOptions
	if base != nil {
		t = *base
	}
	t.Timeout = timeout
	return &t
}

// newHTTPClient builds the connection's HTTP client. It is created once per
// instance and reused by every query and health check until settings change.
func newHTTPClient(ctx context.Context, s backend.DataSourceInstanceSettings, cfg clientConfig) (*http.Client, error) {
	opts, err := clientOptions(ctx, s, cfg)
	if err != nil {
		return nil, err
	}
	c, err := httpclient.New(opts)
	if err != nil {
		return nil, fmt.Errorf("could not create the HTTP client: %w", err)
	}
	return c, nil
}
