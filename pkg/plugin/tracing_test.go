package plugin

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// tracedDS is a connection whose HTTP client records spans in memory.
func tracedDS(t *testing.T, url string, jsonData map[string]any, secure map[string]string, manifestJSON string) (*Datasource, *tracetest.SpanRecorder) {
	t.Helper()
	jsonData["manifest"] = "demo"
	b, err := json.Marshal(jsonData)
	if err != nil {
		t.Fatal(err)
	}
	s := backend.DataSourceInstanceSettings{URL: url, JSONData: b, DecryptedSecureJSONData: secure}
	inst, err := NewDatasource(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	ds := inst.(*Datasource)
	ds.source = staticSource{mustManifest(t, manifestJSON)}

	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	client, err := newHTTPClient(context.Background(), s, clientConfig{
		timeout:  5 * time.Second,
		policy:   HostPolicy,
		resolver: net.DefaultResolver,
		redact:   ds.redact,
		tracer:   tp.Tracer("test"),
	})
	if err != nil {
		t.Fatal(err)
	}
	ds.client = client
	return ds, rec
}

// spanText is everything a span sends to the tracing backend that could carry a secret.
func spanText(s sdktrace.ReadOnlySpan) string {
	var b strings.Builder
	b.WriteString(s.Name() + " " + s.Status().Description)
	for _, a := range s.Attributes() {
		b.WriteString(" " + string(a.Key) + "=" + a.Value.String())
	}
	for _, e := range s.Events() {
		b.WriteString(" " + e.Name)
		for _, a := range e.Attributes {
			b.WriteString(" " + string(a.Key) + "=" + a.Value.String())
		}
	}
	return b.String()
}

func outgoingSpan(t *testing.T, rec *tracetest.SpanRecorder) sdktrace.ReadOnlySpan {
	t.Helper()
	for _, s := range rec.Ended() {
		if s.Name() == outgoingSpanName {
			return s
		}
	}
	t.Fatalf("no %q span recorded", outgoingSpanName)
	return nil
}

func attr(s sdktrace.ReadOnlySpan, key string) string {
	for _, a := range s.Attributes() {
		if string(a.Key) == key {
			return a.Value.String()
		}
	}
	return ""
}

func TestOutgoingSpansAreRedacted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	tests := []struct {
		name     string
		jsonData map[string]any
		secure   map[string]string
		manifest string
	}{
		{
			name:     "api key in the query string",
			jsonData: map[string]any{"authType": "apiKey"},
			secure:   map[string]string{"apiKey": "query-secret"},
			manifest: `{"name":"demo","auth":{"types":["apiKey"],"apiKey":{"in":"query","name":"key"}},"queries":[{"id":"q","request":{"path":"/"}}]}`,
		},
		{
			name:     "secret field in the path, needing escaping",
			jsonData: map[string]any{},
			secure:   map[string]string{"config.tenant": "path secret/1"},
			manifest: `{"name":"demo","connection":{"fields":[{"key":"tenant","type":"secret"}]},"queries":[{"id":"q","request":{"path":"/t/${config.tenant}"}}]}`,
		},
		{
			name:     "secret field in a query parameter",
			jsonData: map[string]any{},
			secure:   map[string]string{"config.sig": "sig&value=1"},
			manifest: `{"name":"demo","connection":{"fields":[{"key":"sig","type":"secret"}]},"queries":[{"id":"q","request":{"path":"/","query":{"sig":"${config.sig}"}}}]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ds, rec := tracedDS(t, srv.URL, tt.jsonData, tt.secure, tt.manifest)
			if res := run(t, ds, `{"queryId":"q"}`); res.Error == nil {
				t.Fatal("expected the 401 to fail the query")
			}
			span := outgoingSpan(t, rec)
			text := spanText(span)
			for _, v := range tt.secure {
				for _, form := range []string{v, neturl.QueryEscape(v), neturl.PathEscape(v)} {
					if strings.Contains(text, form) {
						t.Errorf("span leaks %q: %s", form, text)
					}
				}
			}
			if u := attr(span, attrHTTPURL); !strings.Contains(u, "***") || !strings.HasPrefix(u, srv.URL) {
				t.Errorf("http.url = %q, want the redacted request URL", u)
			}
			if got := attr(span, attrHTTPStatusCode); got != "401" {
				t.Errorf("http.status_code = %q, want 401", got)
			}
			if span.Status().Code != codes.Error || span.SpanKind() != trace.SpanKindClient {
				t.Errorf("status = %v, kind = %v", span.Status(), span.SpanKind())
			}
		})
	}
}

func TestOutgoingSpanTransportErrorIsRedacted(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // connection refused: the transport error repeats the URL

	ds, rec := tracedDS(t, url, map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": "query-secret"},
		`{"name":"demo","auth":{"types":["apiKey"],"apiKey":{"in":"query","name":"key"}},"queries":[{"id":"q","request":{"path":"/"}}]}`)
	if res := run(t, ds, `{"queryId":"q"}`); res.Error == nil {
		t.Fatal("expected the query to fail")
	}
	span := outgoingSpan(t, rec)
	if text := spanText(span); strings.Contains(text, "query-secret") || !strings.Contains(text, "exception.message=") {
		t.Errorf("want a redacted exception event, got %s", text)
	}
	if span.Status().Code != codes.Error {
		t.Errorf("status = %v, want error", span.Status())
	}
}

func TestOutgoingSpanPropagatesTraceContext(t *testing.T) {
	prev := otel.GetTextMapPropagator()
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTextMapPropagator(prev) })

	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("traceparent")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	ds, rec := tracedDS(t, srv.URL, map[string]any{}, nil, `{"name":"demo","queries":[{"id":"q","request":{"path":"/"}}]}`)
	if res := run(t, ds, `{"queryId":"q"}`); res.Error != nil {
		t.Fatal(res.Error)
	}
	span := outgoingSpan(t, rec)
	if !strings.Contains(got, span.SpanContext().TraceID().String()) {
		t.Errorf("traceparent = %q, want trace %s", got, span.SpanContext().TraceID())
	}
	if attr(span, attrHTTPMethod) != http.MethodGet || span.Status().Code == codes.Error {
		t.Errorf("unexpected span: %s", spanText(span))
	}
}

func TestMiddlewaresReplaceOnlyTracing(t *testing.T) {
	names := func(ms []httpclient.Middleware) []string {
		out := make([]string, len(ms))
		for i, m := range ms {
			if n, ok := m.(httpclient.MiddlewareName); ok {
				out[i] = n.MiddlewareName()
			}
		}
		return out
	}
	want, got := names(httpclient.DefaultMiddlewares()), names(middlewares(nil, func(s string) string { return s }))
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("middlewares = %v, want the SDK defaults %v", got, want)
	}
}

func TestTraceableURL(t *testing.T) {
	redact := func(s string) string { return strings.ReplaceAll(s, "k1", "***") }
	tests := []struct {
		name, in, want string
	}{
		{"user info is dropped", "https://user:pw@api.example.com/x", "https://api.example.com/x"},
		{"secrets are redacted", "https://api.example.com/x?key=k1", "https://api.example.com/x?key=***"},
		{"plain URL is kept", "https://api.example.com/x?a=1", "https://api.example.com/x?a=1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := neturl.Parse(tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if got := traceableURL(u, redact); got != tt.want {
				t.Errorf("traceableURL = %q, want %q", got, tt.want)
			}
			if u.User == nil && strings.Contains(tt.in, "@") {
				t.Error("the request URL itself must not be changed")
			}
		})
	}
	if traceableURL(nil, redact) != "" {
		t.Error("nil URL must record nothing")
	}
	if got := redactAll("https://x/?k=v"); got != "***" {
		t.Errorf("redactAll = %q", got)
	}
}
