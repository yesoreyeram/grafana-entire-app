package plugin

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

const inspectSecret = "pw-s3cret"

// inspectFixture is a connection to an upstream that echoes the connection's
// secret, sets a cookie and returns a field the manifest may leave out.
type inspectFixture struct {
	ds       *Datasource
	upstream *atomic.Int32
	metrics  *runtimeMetrics
	logger   *levelLogger
}

// newInspectFixture opens gate C1, which is closed in production (SEC-INSP-11).
func newInspectFixture(t *testing.T, status int, body string) inspectFixture {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Set-Cookie", "sid=cookie-value")
		w.Header().Set("X-Trace", inspectSecret)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	f := inspectFixture{upstream: &calls, metrics: newRuntimeMetrics(prometheus.NewRegistry()), logger: &levelLogger{}}
	d := testDeps(t)
	d.metrics, d.logger = f.metrics, f.logger
	d.inspect = processInspectGate()
	d.inspect.cacheVerified = true
	f.ds = newDSWith(t, d, srv.URL, map[string]any{"authType": "basic", "username": "bob"}, map[string]string{"password": inspectSecret})
	return f
}

func (f inspectFixture) counted(outcome inspectOutcome) float64 {
	return testutil.ToFloat64(f.metrics.inspects.WithLabelValues(string(outcome)))
}

// callInspect posts body to the inspect route.
func callInspect(t *testing.T, ds *Datasource, user *backend.User, headers map[string][]string, body string) *backend.CallResourceResponse {
	t.Helper()
	return callManifest(t, ds, &backend.CallResourceRequest{
		PluginContext: backend.PluginContext{User: user}, Path: "inspect", Method: http.MethodPost, Headers: headers, Body: []byte(body),
	})
}

const inspectRaw = `{"query":{"refId":"A","queryId":"raw"},"from":"now-1h","to":"now"}`

// inspectAnswer is the route's 200 envelope as a client reads it.
type inspectAnswer struct {
	Frame       json.RawMessage  `json:"frame"`
	Error       string           `json:"error"`
	Status      int              `json:"status"`
	ErrorSource string           `json:"errorSource"`
	Request     *requestSummary  `json:"request"`
	Response    *responseSummary `json:"response"`
}

func decodeInspect(t *testing.T, res *backend.CallResourceResponse) inspectAnswer {
	t.Helper()
	if res.Status != http.StatusOK {
		t.Fatalf("status = %d %s, want 200", res.Status, res.Body)
	}
	var out inspectAnswer
	if err := json.Unmarshal(res.Body, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// SEC-INSP-01, SEC-INSP-02: only a registry editor, interactively, gets the
// details from the route; anyone else is refused before any upstream call.
func TestInspectRouteNeedsRegistryEditor(t *testing.T) {
	for _, tc := range draftCallers {
		t.Run(tc.name, func(t *testing.T) {
			f := newInspectFixture(t, http.StatusOK, `[{"key":"v","unmapped":"internal"}]`)
			var headers map[string][]string
			if tc.fromAlert {
				headers = map[string][]string{"Fromalert": {"true"}}
			}

			got := callInspect(t, f.ds, tc.user, headers, inspectRaw)

			if cc := got.Headers["Cache-Control"]; len(cc) != 1 || cc[0] != "no-store, private" {
				t.Errorf("Cache-Control = %v, want no-store, private", cc)
			}
			if !tc.allowed {
				if got.Status != http.StatusForbidden || got.ErrorSource != backend.ErrorSourceDownstream || !strings.Contains(string(got.Body), `"inspect_refused"`) {
					t.Fatalf("answer = %d %q %s, want a downstream 403 inspect_refused", got.Status, got.ErrorSource, got.Body)
				}
				if f.upstream.Load() != 0 {
					t.Error("a refused caller reached the upstream")
				}
				if f.counted(inspectRefused) != 1 || f.counted(inspectShown) != 0 {
					t.Error("the refusal is not counted once as refused")
				}
				if e := f.logger.only(t, "Inspect request refused"); e.level != "warn" || e.fields["inspect"] != "refused" {
					t.Errorf("log line = %+v", e)
				}
				return
			}
			out := decodeInspect(t, got)
			if out.Response == nil || !strings.Contains(out.Response.Body, "internal") || len(out.Response.Headers) == 0 {
				t.Fatalf("response = %+v, want its headers and body", out.Response)
			}
			if f.counted(inspectShown) != 1 {
				t.Error("the run is not counted as shown")
			}
			if e := f.logger.only(t, "Query succeeded"); e.fields["inspect"] != "shown" {
				t.Errorf("log fields = %+v, want inspect=shown", e.fields)
			}
		})
	}
}

// The envelope holds the redacted details; the frame inside it never does.
func TestInspectRouteReportsTheRedactedExchange(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       string
		wantStatus int
		wantError  bool
	}{
		{"success", http.StatusOK, `[{"key":"pw-s3cret"}]`, http.StatusOK, false},
		{"upstream error", http.StatusBadGateway, `{"error":"pw-s3cret rejected"}`, http.StatusBadGateway, true},
		{"not JSON", http.StatusOK, `<html>pw-s3cret</html>`, http.StatusBadGateway, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newInspectFixture(t, tt.status, tt.body)

			res := callInspect(t, f.ds, registryEditor, nil, inspectRaw)

			out := decodeInspect(t, res)
			if out.Status != tt.wantStatus || (out.Error != "") != tt.wantError {
				t.Errorf("status = %d, error = %q; want %d, error %v", out.Status, out.Error, tt.wantStatus, tt.wantError)
			}
			if tt.wantError && out.ErrorSource != string(backend.ErrorSourceDownstream) {
				t.Errorf("errorSource = %q, want downstream", out.ErrorSource)
			}
			if out.Request == nil || out.Response == nil || out.Response.Status != tt.status || out.Response.Body == "" {
				t.Fatalf("request = %+v, response = %+v; want both", out.Request, out.Response)
			}
			for _, leak := range []string{"s3cret", "cookie-value"} {
				if strings.Contains(string(res.Body), leak) {
					t.Errorf("the answer leaks %q: %s", leak, res.Body)
				}
			}
			if !strings.Contains(string(res.Body), `{"name":"X-Trace","value":"***"}`) {
				t.Errorf("the answer lacks the redacted response header: %s", res.Body)
			}
			var frame data.Frame
			if err := json.Unmarshal(out.Frame, &frame); err != nil {
				t.Fatal(err)
			}
			assertNoInspectDetails(t, &frame)
		})
	}
}

// A query that fails before anything is sent has no exchange to describe, and
// one that got no answer has a request only.
func TestInspectRouteReportsWhatExists(t *testing.T) {
	f := newInspectFixture(t, http.StatusOK, `[]`)
	out := decodeInspect(t, callInspect(t, f.ds, registryEditor, nil, `{"query":{"queryId":"nope"},"from":"now-1h","to":"now"}`))
	if out.Status != http.StatusBadRequest || out.Error == "" || out.Request != nil || out.Response != nil || out.Frame != nil {
		t.Errorf("unknown query = %+v, want only an error", out)
	}

	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	d := testDeps(t)
	d.inspect = inspectGate{allowed: processInspectGate().allowed, cacheVerified: true}
	out = decodeInspect(t, callInspect(t, newDSWith(t, d, srv.URL, map[string]any{}, nil), registryEditor, nil, inspectRaw))
	if out.Error == "" || out.Request == nil || out.Response != nil {
		t.Errorf("unreachable upstream = %+v, want a request and no response", out)
	}
}

// SEC-INSP-11: until gate C1 has evidence the route answers 503 to inspectors,
// and a check that fails never shows details (SEC-INSP-01).
func TestInspectRouteFailsClosed(t *testing.T) {
	allowed := processInspectGate().allowed
	failing := func(*backend.User, bool) (bool, error) { return true, errors.New("authz timeout") }
	tests := []struct {
		name       string
		gate       inspectGate
		user       *backend.User
		wantStatus int
		wantCode   string
		wantSource backend.ErrorSource
	}{
		{"production gate, inspector", processInspectGate(), registryEditor, http.StatusServiceUnavailable, "inspect_unavailable", backend.ErrorSourceDownstream},
		{"production gate, viewer", processInspectGate(), &backend.User{Role: "Viewer"}, http.StatusForbidden, "inspect_refused", backend.ErrorSourceDownstream},
		{"gate C1 closed", inspectGate{allowed: allowed}, registryEditor, http.StatusServiceUnavailable, "inspect_unavailable", backend.ErrorSourceDownstream},
		{"check failed", inspectGate{allowed: failing, cacheVerified: true}, registryEditor, http.StatusServiceUnavailable, "inspect_unavailable", backend.ErrorSourcePlugin},
		{"no check configured", inspectGate{cacheVerified: true}, registryEditor, http.StatusServiceUnavailable, "inspect_unavailable", backend.ErrorSourcePlugin},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newInspectFixture(t, http.StatusOK, `[{"key":"v"}]`)
			f.ds.inspect = tt.gate

			got := callInspect(t, f.ds, tt.user, nil, inspectRaw)

			if got.Status != tt.wantStatus || got.ErrorSource != tt.wantSource || !strings.Contains(string(got.Body), tt.wantCode) {
				t.Errorf("answer = %d %q %s, want %d %q %s", got.Status, got.ErrorSource, got.Body, tt.wantStatus, tt.wantSource, tt.wantCode)
			}
			if f.upstream.Load() != 0 {
				t.Error("a closed gate reached the upstream")
			}
			if tt.wantStatus == http.StatusServiceUnavailable && f.counted(inspectUnavailable) != 1 {
				t.Error("the answer is not counted as unavailable")
			}
			if strings.Contains(string(got.Body), "authz timeout") {
				t.Error("the answer quotes the check's error")
			}
		})
	}
}

func TestInspectRouteRefusesBadRequests(t *testing.T) {
	f := newInspectFixture(t, http.StatusOK, `[]`)
	for name, body := range map[string]string{
		"not JSON":        `{`,
		"no query":        `{"from":"now-1h","to":"now"}`,
		"query is a list": `{"query":[],"from":"now-1h","to":"now"}`,
		"no time range":   `{"query":{"queryId":"raw"}}`,
		"bad from":        `{"query":{"queryId":"raw"},"from":"yesterdayish","to":"now"}`,
		"bad to":          `{"query":{"queryId":"raw"},"from":"now-1h","to":"soon"}`,
	} {
		if got := callInspect(t, f.ds, registryEditor, nil, body); got.Status != http.StatusBadRequest {
			t.Errorf("%s: status = %d %s, want 400", name, got.Status, got.Body)
		}
	}
	got := callManifest(t, f.ds, &backend.CallResourceRequest{PluginContext: backend.PluginContext{User: registryEditor}, Path: "inspect", Method: http.MethodGet})
	if got.Status != http.StatusMethodNotAllowed {
		t.Errorf("GET: status = %d, want 405", got.Status)
	}
	if f.upstream.Load() != 0 {
		t.Error("a bad request reached the upstream")
	}
}

// The route reads a query as Grafana's query API does.
func TestInspectQuery(t *testing.T) {
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	ds := &Datasource{now: func() time.Time { return now }}
	tests := []struct {
		name string
		body string
		want backend.DataQuery
	}{
		{"defaults, relative range", `{"query":{"refId":"A"},"from":"now-6h","to":"now"}`,
			backend.DataQuery{RefID: "A", Interval: time.Second, MaxDataPoints: 100, TimeRange: backend.TimeRange{From: now.Add(-6 * time.Hour), To: now}}},
		{"explicit, epoch range", `{"query":{"refId":"B","intervalMs":15000,"maxDataPoints":500},"from":"1766566800000","to":"1766570400000"}`,
			backend.DataQuery{RefID: "B", Interval: 15 * time.Second, MaxDataPoints: 500, TimeRange: backend.TimeRange{From: time.UnixMilli(1766566800000), To: time.UnixMilli(1766570400000)}}},
		{"interval is bounded", `{"query":{"intervalMs":1e300,"maxDataPoints":-1},"from":"now-6h","to":"now"}`,
			backend.DataQuery{Interval: 366 * 24 * time.Hour, MaxDataPoints: 100, TimeRange: backend.TimeRange{From: now.Add(-6 * time.Hour), To: now}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ds.inspectQuery([]byte(tt.body))
			if err != nil {
				t.Fatal(err)
			}
			if got.RefID != tt.want.RefID || got.Interval != tt.want.Interval || got.MaxDataPoints != tt.want.MaxDataPoints ||
				!got.TimeRange.From.Equal(tt.want.TimeRange.From) || !got.TimeRange.To.Equal(tt.want.TimeRange.To) {
				t.Errorf("query = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// assertNoInspectDetails fails when a frame's metadata has response headers or
// a response body (SEC-INSP-02).
func assertNoInspectDetails(t *testing.T, frame *data.Frame) {
	t.Helper()
	raw, err := json.Marshal(frame.Meta.Custom)
	if err != nil {
		t.Fatal(err)
	}
	var custom struct {
		Response map[string]any `json:"response"`
	}
	if err := json.Unmarshal(raw, &custom); err != nil {
		t.Fatal(err)
	}
	if custom.Response == nil {
		t.Errorf("frame meta lost the response summary: %s", raw)
	}
	for _, key := range []string{"headers", "body"} {
		if _, ok := custom.Response[key]; ok {
			t.Errorf("frame meta has response.%s: %s", key, raw)
		}
	}
}

// SEC-INSP-02, SEC-INSP-03: QueryData never shows the details or asks who may
// see them, whoever the caller; a query that asked still runs and says why.
func TestQueryDataNeverShowsInspectDetails(t *testing.T) {
	for _, tc := range draftCallers {
		for _, asked := range []bool{true, false} {
			for _, status := range []int{http.StatusOK, http.StatusBadGateway} {
				name := tc.name + map[bool]string{true: ", asked, ", false: ", plain, "}[asked] + http.StatusText(status)
				t.Run(name, func(t *testing.T) {
					f := newInspectFixture(t, status, `[{"key":"v"}]`)
					f.ds.inspect.allowed = func(*backend.User, bool) (bool, error) {
						t.Error("QueryData asked who may inspect")
						return true, nil
					}
					var headers map[string]string
					if tc.fromAlert {
						headers = map[string]string{backend.FromAlertHeaderName: "true"}
					}
					query := `{"queryId":"raw"}`
					want := inspectOutcome("")
					if asked {
						query = `{"queryId":"raw","inspect":true}`
						want = inspectWithheld
						if tc.fromAlert {
							want = inspectAlert
						}
					}

					res := runAs(t, f.ds, tc.user, headers, query)

					if (res.Error == nil) != (status == http.StatusOK) || len(res.Frames) != 1 {
						t.Fatalf("result = %+v", res)
					}
					assertNoInspectDetails(t, res.Frames[0])
					assertWithheldNotice(t, res.Frames[0], want == inspectWithheld)
					for _, outcome := range []inspectOutcome{inspectWithheld, inspectAlert, inspectShown} {
						if got := f.counted(outcome); got != float64(boolToInt(outcome == want)) {
							t.Errorf("entire_inspect_total{outcome=%q} = %v", outcome, got)
						}
					}
					msg := map[bool]string{true: "Query succeeded", false: "Query failed"}[status == http.StatusOK]
					logged, present := f.logger.only(t, msg).fields["inspect"]
					if present != asked || (asked && logged != string(want)) {
						t.Errorf("log field inspect = %v (present %v), want %q", logged, present, want)
					}
				})
			}
		}
	}
}

func assertWithheldNotice(t *testing.T, frame *data.Frame, want bool) {
	t.Helper()
	custom := frame.Meta.Custom.(map[string]any)
	if got := custom["inspect"]; (got == "withheld") != want || (!want && got != nil) {
		t.Errorf("custom.inspect = %v, want withheld: %v", got, want)
	}
	if !want {
		if len(frame.Meta.Notices) != 0 {
			t.Errorf("notices = %+v, want none", frame.Meta.Notices)
		}
		return
	}
	if len(frame.Meta.Notices) != 1 || frame.Meta.Notices[0].Severity != data.NoticeSeverityInfo || frame.Meta.Notices[0].Text != inspectWithheldNotice {
		t.Errorf("notices = %+v, want the info notice", frame.Meta.Notices)
	}
}

// SQL queries have nothing to inspect, so they ignore the flag.
func TestSQLQueriesIgnoreTheInspectFlag(t *testing.T) {
	d := testDeps(t)
	m := newRuntimeMetrics(prometheus.NewRegistry())
	d.metrics = m
	d.source = staticSource{&manifest.Manifest{Name: "db", Kind: manifest.KindSQL, Driver: "postgres"}}
	ds := newTestDatasource(t, d, "", map[string]any{"manifest": "db"}, nil)

	run(t, ds, `{"queryId":"q","inspect":true}`)

	if got := testutil.CollectAndCount(m.inspects); got != 0 {
		t.Errorf("a sql query counted %d inspect outcomes, want none", got)
	}
}
