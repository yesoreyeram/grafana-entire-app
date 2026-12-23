package plugin

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// fakeResolver answers every lookup with addr and records the hosts asked
// for, so tests resolve names without DNS.
type fakeResolver struct {
	addr  netip.Addr
	mu    sync.Mutex
	hosts []string
}

func (r *fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hosts = append(r.hosts, host)
	return []netip.Addr{r.addr}, nil
}

func (r *fakeResolver) asked() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.hosts...)
}

// TST-NFR-02: the factory wires every injected dependency into the connection.
func TestDatasourceFactoryUsesInjectedDeps(t *testing.T) {
	d := testDeps(t)
	d.source = staticSource{mustManifest(t, testManifest)}
	d.tracker = newConnectionSet()
	d.resolver = &fakeResolver{addr: netip.MustParseAddr("127.0.0.1")}
	d.logger = &levelLogger{}
	d.metrics = nopMetrics{}
	fixed := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	d.now = func() time.Time { return fixed }

	ds := newTestDatasource(t, d, "", map[string]any{"manifest": "demo"}, nil)

	if ds.err != nil {
		t.Fatalf("configure failed: %v", ds.err)
	}
	if ds.source != d.source || ds.policy != d.policy || ds.resolver != d.resolver || ds.logger != d.logger || ds.metrics != d.metrics {
		t.Errorf("connection doesn't hold the injected dependencies: %+v", ds)
	}
	if !ds.clock().Equal(fixed) {
		t.Errorf("clock = %v, want the injected %v", ds.clock(), fixed)
	}
	if !d.tracker.has(ds) {
		t.Error("connection is not in the injected connection set")
	}
	ds.Dispose()
	if d.tracker.has(ds) {
		t.Error("a disposed connection is still tracked")
	}
}

// Requests resolve hosts through the injected resolver, not the system DNS.
func TestHTTPRequestsResolveThroughInjectedResolver(t *testing.T) {
	target := newRecorder(t)
	_, port, err := net.SplitHostPort(strings.TrimPrefix(target.srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	resolver := &fakeResolver{addr: netip.MustParseAddr("127.0.0.1")}
	d := testDeps(t)
	d.resolver = resolver

	ds := newDSWith(t, d, "http://api.entire.test:"+port, map[string]any{}, nil)
	if res := run(t, ds, `{"queryId":"raw"}`); res.Error != nil {
		t.Fatalf("query failed: %v", res.Error)
	}
	if got := resolver.asked(); len(got) == 0 || got[0] != "api.entire.test" {
		t.Errorf("resolver asked for %v, want api.entire.test", got)
	}
	if target.hits.Load() != 1 {
		t.Errorf("upstream received %d requests, want 1", target.hits.Load())
	}
}

// Database dials resolve through the injected resolver too, and the host
// policy checks the address it returns (SQL-NFR-06).
func TestSQLDialsResolveThroughInjectedResolver(t *testing.T) {
	resolver := &fakeResolver{addr: netip.MustParseAddr("169.254.169.254")}
	d := testDeps(t)
	d.resolver = resolver
	ds := newTestDatasource(t, d, "", map[string]any{"manifest": "demo"}, nil)

	_, err := ds.sqlOptions.Dial(context.Background(), "tcp", "db.entire.test:5432")

	if err == nil || !strings.Contains(err.Error(), "metadata") {
		t.Fatalf("dial error = %v, want a metadata address refusal", err)
	}
	if got := resolver.asked(); len(got) != 1 || got[0] != "db.entire.test" {
		t.Errorf("resolver asked for %v, want db.entire.test", got)
	}
}

// The health request's time range is taken from the injected clock: the hour
// before now.
func TestHealthTimeRangeUsesInjectedClock(t *testing.T) {
	var from, to string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from, to = r.URL.Query().Get("from"), r.URL.Query().Get("to")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	d := testDeps(t)
	d.now = func() time.Time { return now }
	d.source = staticSource{mustManifest(t, `{"name":"demo",
		"health":{"path":"/health","query":{"from":"${__from:ms}","to":"${__to:ms}"}},
		"queries":[{"id":"raw","request":{"path":"/stats"}}]}`)}
	ds := newTestDatasource(t, d, srv.URL, map[string]any{"manifest": "demo"}, nil)

	res, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})

	if err != nil || res.Status != backend.HealthStatusOk {
		t.Fatalf("health = %+v, %v; want ok", res, err)
	}
	wantFrom := strconv.FormatInt(now.Add(-time.Hour).UnixMilli(), 10)
	wantTo := strconv.FormatInt(now.UnixMilli(), 10)
	if from != wantFrom || to != wantTo {
		t.Errorf("health range from=%s to=%s, want from=%s to=%s", from, to, wantFrom, wantTo)
	}
}

// A connection created without a host policy refuses every request instead
// of allowing every host.
func TestMissingHostPolicyFailsTheConnection(t *testing.T) {
	d := testDeps(t)
	d.policy = nil
	ds := newDSWith(t, d, "https://api.example.com", map[string]any{}, nil)

	if !errors.Is(ds.err, errNoHostPolicy) {
		t.Fatalf("configure error = %v, want errNoHostPolicy", ds.err)
	}
	if res := run(t, ds, `{"queryId":"raw"}`); res.Error == nil || !strings.Contains(res.Error.Error(), "no host policy") {
		t.Errorf("query error = %v, want the missing policy error", res.Error)
	}
}

// The production factory takes the process defaults.
func TestProcessDepsAreTheProcessDefaults(t *testing.T) {
	d := processDeps()
	if d.source != Registry || d.policy != HostPolicy || d.resolver != net.DefaultResolver || d.tracker != connections || d.now == nil {
		t.Errorf("processDeps = %+v, want the package defaults", d)
	}
	if d.metrics != Metrics || d.logger != backend.Logger {
		t.Error("processDeps doesn't use the process metrics and logger")
	}
}
