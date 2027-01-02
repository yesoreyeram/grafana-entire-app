package plugin

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
)

// failingSource is a registry that can't resolve any manifest.
type failingSource struct{ err error }

func (s failingSource) Resolve(context.Context, string, bool) (Resolved, error) {
	return Resolved{}, s.err
}

var (
	errRegistryDown  = &registryReadError{err: errors.New("cannot reach the manifest registry: connection refused")}
	errNotInRegistry = errors.New(`manifest "demo" is not in the registry`)
)

// REL-FR-01: Entire's own faults are plugin errors; the user's, the
// upstream's and Grafana's cancellations are downstream.
func TestSourceOf(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want backend.ErrorSource
	}{
		{"registry read failure", errRegistryDown, backend.ErrorSourcePlugin},
		{"wrapped registry read failure", fmt.Errorf("resolve: %w", errRegistryDown), backend.ErrorSourcePlugin},
		{"connection closed", fmt.Errorf("pool: %w", errConnectionClosed), backend.ErrorSourcePlugin},
		{"marked plugin error", backend.PluginError(errors.New("bug")), backend.ErrorSourcePlugin},
		{"registry read cancelled", &registryReadError{err: context.Canceled}, backend.ErrorSourceDownstream},
		{"registry read past the query deadline", &registryReadError{err: context.DeadlineExceeded}, backend.ErrorSourceDownstream},
		{"manifest missing", errNotInRegistry, backend.ErrorSourceDownstream},
		{"anything else", errors.New("upstream said no"), backend.ErrorSourceDownstream},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sourceOf(tt.err); got != tt.want {
				t.Fatalf("sourceOf(%v) = %q, want %q", tt.err, got, tt.want)
			}
		})
	}
}

func TestClassifiedErrorStatus(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want backend.Status
	}{
		{"plugin fault is unavailable", errRegistryDown, http.StatusServiceUnavailable},
		{"deadline is a gateway timeout", context.DeadlineExceeded, backend.StatusTimeout},
		{"user error is a bad request", errNotInRegistry, backend.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := classifiedError(tt.err, "msg")
			if res.Status != tt.want || res.Error == nil || res.Error.Error() != "msg" {
				t.Fatalf("classifiedError = %v (status %d), want %d", res.Error, res.Status, tt.want)
			}
		})
	}
}

// REL-FR-01: every way a query can fail answers with a source.
func TestQueryFailuresNameTheirSource(t *testing.T) {
	upstream := func(status int, body string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	ok := upstream(http.StatusOK, `{"users":[]}`)
	tests := []struct {
		name       string
		url        string
		source     ManifestSource // nil keeps the test manifest
		policy     *netguard.Config
		query      string
		wantStatus backend.Status
		wantSource backend.ErrorSource
	}{
		{name: "query JSON", url: ok, query: `{`, wantStatus: backend.StatusBadRequest, wantSource: backend.ErrorSourceDownstream},
		{name: "registry unreachable", url: ok, source: failingSource{errRegistryDown}, query: `{"queryId":"raw"}`,
			wantStatus: http.StatusServiceUnavailable, wantSource: backend.ErrorSourcePlugin},
		{name: "manifest not in registry", url: ok, source: failingSource{errNotInRegistry}, query: `{"queryId":"raw"}`,
			wantStatus: backend.StatusBadRequest, wantSource: backend.ErrorSourceDownstream},
		{name: "unknown query", url: ok, query: `{"queryId":"nope"}`, wantStatus: backend.StatusBadRequest, wantSource: backend.ErrorSourceDownstream},
		{name: "host policy refusal", url: ok, policy: &netguard.Config{}, query: `{"queryId":"raw"}`,
			wantStatus: backend.StatusForbidden, wantSource: backend.ErrorSourceDownstream},
		{name: "upstream error", url: upstream(http.StatusInternalServerError, `{}`), query: `{"queryId":"raw"}`,
			wantStatus: backend.StatusBadGateway, wantSource: backend.ErrorSourceDownstream},
		{name: "response doesn't match the frame mapping", url: upstream(http.StatusOK, `{"users":"none"}`), query: `{"queryId":"users"}`,
			wantStatus: backend.StatusBadRequest, wantSource: backend.ErrorSourceDownstream},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := testDeps(t)
			if tt.policy != nil {
				d = d.withPolicy(t, *tt.policy)
			}
			ds := newDSWith(t, d, tt.url, map[string]any{"team": "core"}, nil)
			if tt.source != nil {
				ds.source = tt.source
			}
			res := run(t, ds, tt.query)
			if res.Error == nil || res.Status != tt.wantStatus || res.ErrorSource != tt.wantSource {
				t.Fatalf("got %v (status %d, source %q), want status %d from %q", res.Error, res.Status, res.ErrorSource, tt.wantStatus, tt.wantSource)
			}
		})
	}
}

// REL-FR-01: Save & test names the source of a failed check.
func TestHealthFailuresNameTheirSource(t *testing.T) {
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(down.Close)
	tests := []struct {
		name   string
		source ManifestSource
		want   backend.ErrorSource
	}{
		{"registry unreachable", failingSource{errRegistryDown}, backend.ErrorSourcePlugin},
		{"manifest not in registry", failingSource{errNotInRegistry}, backend.ErrorSourceDownstream},
		{"upstream refuses", staticSource{mustManifest(t, `{"name":"demo","health":{"path":"/"},"queries":[{"id":"q","request":{"path":"/"}}]}`)}, backend.ErrorSourceDownstream},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ds := newDS(t, down.URL, map[string]any{}, nil)
			ds.source = tt.source
			res, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
			if err != nil || res.Status != backend.HealthStatusError || res.ErrorSource != tt.want {
				t.Fatalf("health = %+v, %v; want an error from %q", res, err, tt.want)
			}
		})
	}
	if got := panicHealthResult().ErrorSource; got != backend.ErrorSourcePlugin {
		t.Errorf("a panicked check has source %q, want plugin", got)
	}
}

// REL-FR-01: failed resource calls name their source.
func TestResourceFailuresNameTheirSource(t *testing.T) {
	tests := []struct {
		name       string
		source     ManifestSource
		path       string
		wantStatus int
		want       backend.ErrorSource
	}{
		{"registry unreachable", failingSource{errRegistryDown}, "manifest", http.StatusServiceUnavailable, backend.ErrorSourcePlugin},
		{"manifest not in registry", failingSource{errNotInRegistry}, "manifest", http.StatusBadRequest, backend.ErrorSourceDownstream},
		{"unknown resource", failingSource{errNotInRegistry}, "other", http.StatusNotFound, backend.ErrorSourceDownstream},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ds := newDS(t, "http://example.com", map[string]any{}, nil)
			ds.source = tt.source
			var got *backend.CallResourceResponse
			sender := backend.CallResourceResponseSenderFunc(func(r *backend.CallResourceResponse) error { got = r; return nil })
			if err := ds.CallResource(context.Background(), &backend.CallResourceRequest{Path: tt.path, URL: tt.path}, sender); err != nil {
				t.Fatal(err)
			}
			if got.Status != tt.wantStatus || got.ErrorSource != tt.want {
				t.Fatalf("resource = %d from %q, want %d from %q", got.Status, got.ErrorSource, tt.wantStatus, tt.want)
			}
		})
	}
	if got := panicResourceResponse().ErrorSource; got != backend.ErrorSourcePlugin {
		t.Errorf("a panicked resource call has source %q, want plugin", got)
	}
}

// REL-FR-01: backend.ErrDataResponse leaves the source empty, which Grafana
// counts as a plugin error. The runtime builds error responses with
// userError, classifiedError or ErrDataResponseWithSource instead.
func TestNoUnclassifiedErrorResponses(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "ErrDataResponse" {
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "backend" {
					t.Errorf("%s: backend.ErrDataResponse has no error source; use userError or classifiedError", fset.Position(sel.Pos()))
				}
			}
			return true
		})
	}
}
