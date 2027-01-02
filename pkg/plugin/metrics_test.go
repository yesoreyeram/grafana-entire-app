package plugin

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

// newTestMetrics returns collectors registered on a registry of their own,
// so tests don't share counts with the process-wide Metrics.
func newTestMetrics(t *testing.T) (*runtimeMetrics, *prometheus.Registry) {
	t.Helper()
	reg := prometheus.NewRegistry()
	return newRuntimeMetrics(reg), reg
}

// metricsDS is a connection to an upstream answering with status and body,
// recording into fresh collectors.
func metricsDS(t *testing.T, status int, body string) (*Datasource, *runtimeMetrics, *prometheus.Registry) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	ds, _ := loggedDS(t, srv.URL)
	m, reg := newTestMetrics(t)
	ds.metrics = m
	return ds, m, reg
}

// OBS-FR-02, REL-FR-01: every query is counted by manifest, query, status
// class and error source, and timed; HTTP answers are sized.
func TestQueryMetrics(t *testing.T) {
	const body = `[{"id":1,"name":"a"}]`
	tests := []struct {
		name        string
		query       string
		upstream    int
		wantLabels  []string // manifest, query, status_class, error_source of the one counted series
		wantSized   bool
		wantCounted bool
	}{
		{name: "success", query: `{"queryId":"raw"}`, upstream: http.StatusOK,
			wantLabels: []string{"demo", "raw", "2xx", "none"}, wantSized: true, wantCounted: true},
		{name: "upstream failure", query: `{"queryId":"raw"}`, upstream: http.StatusInternalServerError,
			wantLabels: []string{"demo", "raw", "5xx", "downstream"}, wantSized: true, wantCounted: true},
		{name: "unknown query id is not a label", query: `{"queryId":"user-typed-` + "x" + `"}`, upstream: http.StatusOK,
			wantLabels: []string{"demo", unknownLabel, "4xx", "downstream"}, wantCounted: true},
		{name: "invalid query JSON", query: `{`, upstream: http.StatusOK,
			wantLabels: []string{unknownLabel, unknownLabel, "4xx", "downstream"}, wantCounted: true},
		{name: "draft runs are not counted", query: `{"queryId":"raw","draft":true}`, upstream: http.StatusOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ds, m, reg := metricsDS(t, tc.upstream, body)
			run(t, ds, tc.query)

			if got := testutil.CollectAndCount(m.requests); got != boolToInt(tc.wantCounted) {
				t.Fatalf("want %d request series, got %d", boolToInt(tc.wantCounted), got)
			}
			if !tc.wantCounted {
				return
			}
			if got := testutil.ToFloat64(m.requests.WithLabelValues(tc.wantLabels...)); got != 1 {
				t.Fatalf("requests%v = %v, want 1", tc.wantLabels, got)
			}
			if got := histogramCount(t, reg, "entire_request_duration_seconds"); got != 1 {
				t.Fatalf("want one duration observation, got %d", got)
			}
			wantSized := uint64(0)
			if tc.wantSized {
				wantSized = 1
			}
			if got := histogramCount(t, reg, "entire_response_bytes"); got != wantSized {
				t.Fatalf("want %d response size observations, got %d", wantSized, got)
			}
		})
	}
}

// OBS-NFR-01: labels hold manifest and query ids, the status class and the
// error source only,
// never URLs, parameter values or connection identifiers.
func TestQueryMetricLabelsAreBounded(t *testing.T) {
	ds, _, reg := metricsDS(t, http.StatusOK, `[]`)
	for _, q := range []string{
		`{"queryId":"raw","params":{"q":"param-value-1"}}`,
		`{"queryId":"raw","params":{"q":"param-value-2"}}`,
		`{"queryId":"attacker-chosen-1"}`,
		`{"queryId":"attacker-chosen-2"}`,
	} {
		run(t, ds, q)
	}
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{"manifest": true, "query": true, "status_class": true, "error_source": true}
	for _, f := range families {
		for _, metric := range f.GetMetric() {
			for _, l := range metric.GetLabel() {
				if !allowed[l.GetName()] {
					t.Errorf("%s has unexpected label %q", f.GetName(), l.GetName())
				}
				for _, banned := range []string{"param-value", "attacker-chosen", "http", ds.uid} {
					if strings.Contains(l.GetValue(), banned) {
						t.Errorf("%s label %s=%q carries client or connection data", f.GetName(), l.GetName(), l.GetValue())
					}
				}
			}
		}
	}
	// Two parameter values and two unknown ids collapse into two series.
	if got := testutil.CollectAndCount(ds.metrics.(*runtimeMetrics).requests); got != 2 {
		t.Fatalf("want 2 request series (raw/2xx, unknown/4xx), got %d", got)
	}
}

func TestStatusClass(t *testing.T) {
	tests := map[int]string{0: unknownLabel, 99: unknownLabel, 200: "2xx", 302: "3xx", 404: "4xx", 504: "5xx", 600: unknownLabel}
	for status, want := range tests {
		if got := statusClass(status); got != want {
			t.Errorf("statusClass(%d) = %q, want %q", status, got, want)
		}
	}
}

func TestStatusClassOfPanickedQuery(t *testing.T) {
	m, _ := newTestMetrics(t)
	m.observeQuery(&queryRecord{manifest: "demo", queryID: "raw", knownQuery: true}, panicResponse(), time.Millisecond)
	if got := testutil.ToFloat64(m.requests.WithLabelValues("demo", "raw", "5xx", "plugin")); got != 1 {
		t.Fatalf("a panicked query counts as a 5xx plugin error, got %v", got)
	}
}

// REL-FR-01: the error_source label is "none" on success and the response's
// source on failure; an unclassified failure counts as a plugin error, as
// Grafana's error-source middleware counts it.
func TestErrorSourceLabel(t *testing.T) {
	tests := []struct {
		name string
		res  backend.DataResponse
		want string
	}{
		{"success", backend.DataResponse{}, "none"},
		{"downstream", userError(backend.StatusBadRequest, "bad"), "downstream"},
		{"plugin", panicResponse(), "plugin"},
		{"unclassified", backend.DataResponse{Error: errors.New("bug"), Status: backend.StatusInternal}, "plugin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := errorSourceLabel(tt.res); got != tt.want {
				t.Fatalf("errorSourceLabel = %q, want %q", got, tt.want)
			}
		})
	}
}

// OBS-FR-02: the registry counts cache hits, misses and failed misses.
func TestRegistryCacheMetrics(t *testing.T) {
	g, ctx := newFlakyGrafana(t)
	reg, now, _ := newTestRegistry(time.Now())
	m, _ := newTestMetrics(t)
	reg.metrics = m

	mustResolve := func() {
		t.Helper()
		if _, err := reg.Resolve(ctx, "demo", false); err != nil {
			t.Fatalf("resolve: %v", err)
		}
	}
	mustResolve()                         // miss: cold cache
	mustResolve()                         // hit
	_, _ = reg.Resolve(ctx, "demo", true) // drafts bypass the cache and are not counted
	*now = now.Add(staleTTL + time.Second)
	g.healthy.Store(false)
	if _, err := reg.Resolve(ctx, "demo", false); err == nil { // miss that fails
		t.Fatal("expected a registry error past the stale window")
	}
	if _, err := reg.Resolve(ctx, "missing", false); err == nil { // miss that fails
		t.Fatal("expected an error for an unknown manifest")
	}

	for name, tc := range map[string]struct {
		c    prometheus.Counter
		want float64
	}{"hits": {m.cacheHits, 1}, "misses": {m.cacheMisses, 3}, "errors": {m.cacheErrors, 2}} {
		if got := testutil.ToFloat64(tc.c); got != tc.want {
			t.Errorf("cache %s = %v, want %v", name, got, tc.want)
		}
	}
}

// The process-wide collectors are registered on the registry the SDK serves.
func TestMetricsAreRegisteredOnDefaultRegistry(t *testing.T) {
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, f := range families {
		found[f.GetName()] = true
	}
	for _, name := range []string{"entire_registry_cache_hits_total", "entire_registry_cache_misses_total", "entire_registry_cache_errors_total"} {
		if !found[name] {
			t.Errorf("%s is not on the default registry", name)
		}
	}
}

func TestNopMetrics(t *testing.T) {
	ds := &Datasource{}
	ds.observer().observeQuery(&queryRecord{}, backend.DataResponse{}, time.Second) // must not panic
}

// histogramCount sums the sample counts of a histogram family.
func histogramCount(t *testing.T, reg *prometheus.Registry, name string) uint64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var n uint64
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
		for _, m := range f.GetMetric() {
			n += m.GetHistogram().GetSampleCount()
		}
	}
	return n
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
