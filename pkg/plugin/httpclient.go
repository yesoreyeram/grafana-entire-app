package plugin

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
)

// clientOptions turns a connection's instance settings into SDK httpclient
// options (HTTP-NFR-03). Grafana's proxy (secure socks), TLS settings and
// default middlewares (tracing, metrics, user agent, error source, response
// limit) come from the SDK. Credentials don't: the manifest decides which auth
// a connection may send, so Grafana's generic basic auth, custom headers and
// forwarded headers are switched off. They would otherwise be added by
// middleware on every hop, redirects to other origins included (AUTH-NFR-02).
func clientOptions(ctx context.Context, s backend.DataSourceInstanceSettings, timeout time.Duration, checkRedirect func(*http.Request, []*http.Request) error) (httpclient.Options, error) {
	opts, err := s.HTTPClientOptions(ctx)
	if err != nil {
		return httpclient.Options{}, fmt.Errorf("could not read the connection's HTTP settings: %w", err)
	}
	opts.BasicAuth = nil
	opts.Header = nil
	opts.ForwardHTTPHeaders = false
	opts.Timeouts = withTimeout(opts.Timeouts, timeout)
	opts.ConfigureClient = func(_ httpclient.Options, c *http.Client) {
		c.CheckRedirect = checkRedirect
	}
	return opts, nil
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
func newHTTPClient(ctx context.Context, s backend.DataSourceInstanceSettings, timeout time.Duration, checkRedirect func(*http.Request, []*http.Request) error) (*http.Client, error) {
	opts, err := clientOptions(ctx, s, timeout, checkRedirect)
	if err != nil {
		return nil, err
	}
	c, err := httpclient.New(opts)
	if err != nil {
		return nil, fmt.Errorf("could not create the HTTP client: %w", err)
	}
	return c, nil
}
