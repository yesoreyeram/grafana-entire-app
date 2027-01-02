package plugin

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
)

func TestClientOptionsDropGrafanaCredentials(t *testing.T) {
	s := backend.DataSourceInstanceSettings{
		BasicAuthEnabled: true,
		BasicAuthUser:    "grafana-user",
		JSONData:         []byte(`{"httpHeaderName1":"X-Extra","timeout":5}`),
		DecryptedSecureJSONData: map[string]string{
			"basicAuthPassword": "pw",
			"httpHeaderValue1":  "header-secret",
		},
	}
	opts, err := clientOptions(context.Background(), s, clientConfig{timeout: 7 * time.Second, policy: testPolicy(t, netguard.Config{}), resolver: net.DefaultResolver})
	if err != nil {
		t.Fatal(err)
	}
	if opts.BasicAuth != nil || len(opts.Header) != 0 || opts.ForwardHTTPHeaders {
		t.Errorf("Grafana credentials must not reach the client: basicAuth=%v header=%v forward=%v", opts.BasicAuth, opts.Header, opts.ForwardHTTPHeaders)
	}
	if opts.Timeouts.Timeout != 7*time.Second {
		t.Errorf("timeout = %v, want the connection's 7s", opts.Timeouts.Timeout)
	}
	if httpclient.DefaultTimeoutOptions.Timeout != 30*time.Second {
		t.Error("shared SDK default timeouts were modified")
	}
}

func TestWithTimeout(t *testing.T) {
	base := &httpclient.TimeoutOptions{Timeout: time.Second, DialTimeout: 3 * time.Second}
	got := withTimeout(base, 9*time.Second)
	if got.Timeout != 9*time.Second || got.DialTimeout != 3*time.Second || base.Timeout != time.Second {
		t.Errorf("withTimeout = %+v, base = %+v", got, base)
	}
	if def := withTimeout(nil, 4*time.Second); def.Timeout != 4*time.Second || def.DialTimeout != httpclient.DefaultTimeoutOptions.DialTimeout {
		t.Errorf("withTimeout(nil) = %+v", def)
	}
}

func TestGrafanaCustomHeadersAndBasicAuthAreNotSent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Extra") != "" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected credentials sent: %v", r.Header)
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{"httpHeaderName1": "X-Extra", "basicAuth": true}, map[string]string{"httpHeaderValue1": "h", "basicAuthPassword": "pw"})

	if res := run(t, ds, `{"queryId":"raw"}`); res.Error != nil {
		t.Fatalf("query failed: %v", res.Error)
	}
}

func TestClientIsReusedAcrossQueries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`[]`)) }))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{}, nil)
	client := ds.client
	for range 2 {
		if res := run(t, ds, `{"queryId":"raw"}`); res.Error != nil {
			t.Fatal(res.Error)
		}
	}
	if ds.client != client {
		t.Error("each query must reuse the connection's client")
	}
}

func TestRequestTimeoutFailsTheQuery(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	defer close(release)
	ds := newDS(t, srv.URL, map[string]any{"timeout": 1}, nil)

	start := time.Now()
	res := run(t, ds, `{"queryId":"raw"}`)
	if res.Error == nil || !strings.Contains(strings.ToLower(res.Error.Error()), "timeout") {
		t.Fatalf("want a timeout error, got %v", res.Error)
	}
	if res.ErrorSource != backend.ErrorSourceDownstream {
		t.Errorf("error source = %q, want downstream", res.ErrorSource)
	}
	if res.Status != backend.StatusTimeout {
		t.Errorf("status = %v, want %v", res.Status, backend.StatusTimeout)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("query took %v, want about 1s", elapsed)
	}
}

func TestConnectionResponseLimit(t *testing.T) {
	big := `[` + strings.Repeat(`"xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx",`, 12000) + `"x"]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(big)) }))
	defer srv.Close()

	cases := []struct {
		name     string
		jsonData map[string]any
		wantErr  string
	}{
		{"default 20 MiB accepts it", map[string]any{}, ""},
		{"1 MiB limit refuses it", map[string]any{"responseLimitMiB": 1}, "upstream request failed: response too large (the limit is 1 MiB)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := run(t, newDS(t, srv.URL, c.jsonData, nil), `{"queryId":"raw"}`)
			if c.wantErr == "" {
				if res.Error != nil {
					t.Fatalf("unexpected error: %v", res.Error)
				}
				return
			}
			if res.Error == nil || !strings.Contains(res.Error.Error(), c.wantErr) {
				t.Fatalf("err = %v, want %q", res.Error, c.wantErr)
			}
		})
	}
}

func TestInvalidLimitsAreReportedByHealthCheck(t *testing.T) {
	ds := newDS(t, "https://api.example.com", map[string]any{"timeout": 500}, nil)
	res, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != backend.HealthStatusError || !strings.Contains(res.Message, "timeout must be a whole number of seconds from 1 to 120") {
		t.Fatalf("health = %+v", res)
	}
}

func TestIsTimeout(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"context deadline", fmt.Errorf("get: %w", context.DeadlineExceeded), true},
		{"client timeout", &url.Error{Op: "Get", URL: "http://x", Err: timeoutError{}}, true},
		{"refused", errors.New("connection refused"), false},
		{"cancelled", context.Canceled, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isTimeout(tt.err); got != tt.want {
				t.Fatalf("isTimeout(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "Client.Timeout exceeded" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return false }
