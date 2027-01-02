package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// panickySource panics when the draft is resolved and serves the manifest
// otherwise, so one query of a request can panic while the others run.
type panickySource struct{ m *manifest.Manifest }

func (s panickySource) Resolve(_ context.Context, _ string, draft bool) (Resolved, error) {
	if draft {
		panic("resolver bug near key k1-secret-value")
	}
	return Resolved{Manifest: s.m}, nil
}

// Error records panic lines alongside registry warnings.
func (l *recordingLogger) Error(msg string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.msgs = append(l.msgs, fmt.Sprint(append([]any{msg}, args...)...))
}

// Debug and Info discard query and lifecycle lines: these tests look at
// panics and registry warnings only.
func (l *recordingLogger) Debug(string, ...any) {}
func (l *recordingLogger) Info(string, ...any)  {}

func (l *recordingLogger) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.msgs, "\n")
}

// panickyDS is a connection whose draft resolution panics, with an API key
// that appears in the panic value.
func panickyDS(t *testing.T, url string) (*Datasource, *recordingLogger) {
	t.Helper()
	ds := newDS(t, url, map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": "k1-secret-value"})
	ds.source = panickySource{ds.source.(staticSource).m}
	ds.uid = "conn-uid"
	logger := &recordingLogger{}
	ds.logger = logger
	return ds, logger
}

func assertPanicLogged(t *testing.T, logger *recordingLogger, handler string) {
	t.Helper()
	logged := logger.all()
	for _, want := range []string{"Recovered from panic", handler, "conn-uid", "resolver bug", "stack"} {
		if !strings.Contains(logged, want) {
			t.Errorf("log lacks %q:\n%s", want, logged)
		}
	}
	if strings.Contains(logged, "k1-secret-value") {
		t.Errorf("log leaks the API key:\n%s", logged)
	}
}

func TestPanicFailsOnlyItsQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"a":1}]`))
	}))
	defer srv.Close()
	ds, logger := panickyDS(t, srv.URL)
	now := time.Now()
	tr := backend.TimeRange{From: now.Add(-time.Hour), To: now}

	resp, err := ds.QueryData(context.Background(), &backend.QueryDataRequest{
		PluginContext: backend.PluginContext{User: registryEditor},
		Queries: []backend.DataQuery{
			{RefID: "A", JSON: []byte(`{"queryId":"raw","draft":true}`), TimeRange: tr},
			{RefID: "B", JSON: []byte(`{"queryId":"raw"}`), TimeRange: tr},
		},
	})
	if err != nil {
		t.Fatalf("QueryData failed for the whole request: %v", err)
	}

	failed := resp.Responses["A"]
	if failed.Error == nil || failed.Status != backend.StatusInternal || failed.ErrorSource != backend.ErrorSourcePlugin {
		t.Fatalf("panicking query: want plugin 500, got %+v", failed)
	}
	if failed.Error.Error() != internalErrorMessage {
		t.Errorf("panic detail reaches the user: %q", failed.Error)
	}
	if ok := resp.Responses["B"]; ok.Error != nil || len(ok.Frames) != 1 || ok.Frames[0].Rows() != 1 {
		t.Errorf("other query lost its result: %+v", ok)
	}
	assertPanicLogged(t, logger, "QueryData")
	if !strings.Contains(logger.all(), "refIdA") {
		t.Errorf("log lacks the ref ID:\n%s", logger.all())
	}
}

func TestPanicInHandlersIsReportedNotRaised(t *testing.T) {
	tests := []struct {
		name    string
		handler string
		call    func(t *testing.T, ds *Datasource)
	}{
		{
			name:    "health check fails with a generic message",
			handler: "CheckHealth",
			call: func(t *testing.T, ds *Datasource) {
				ds.source = alwaysPanics{}
				res, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
				if err != nil || res.Status != backend.HealthStatusError || res.Message != internalErrorMessage {
					t.Errorf("want failed check with generic message, got %+v, %v", res, err)
				}
			},
		},
		{
			name:    "resource call answers 500",
			handler: "CallResource",
			call: func(t *testing.T, ds *Datasource) {
				var got *backend.CallResourceResponse
				sender := backend.CallResourceResponseSenderFunc(func(r *backend.CallResourceResponse) error {
					got = r
					return nil
				})
				err := ds.CallResource(context.Background(), &backend.CallResourceRequest{
					PluginContext: backend.PluginContext{User: registryEditor}, Path: "manifest", URL: "manifest?draft=true",
				}, sender)
				if err != nil || got == nil || got.Status != http.StatusInternalServerError {
					t.Fatalf("want 500 response, got %+v, %v", got, err)
				}
				var body map[string]string
				if err := json.Unmarshal(got.Body, &body); err != nil || body["message"] != internalErrorMessage {
					t.Errorf("want generic message, got %s", got.Body)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ds, logger := panickyDS(t, "http://127.0.0.1:1")
			tc.call(t, ds)
			assertPanicLogged(t, logger, tc.handler)
		})
	}
}

// alwaysPanics panics on every resolution.
type alwaysPanics struct{}

func (alwaysPanics) Resolve(context.Context, string, bool) (Resolved, error) {
	panic("resolver bug near key k1-secret-value")
}

func TestNewDatasourceSetsPanicLogger(t *testing.T) {
	inst, _ := NewDatasource(context.Background(), backend.DataSourceInstanceSettings{UID: "u1", JSONData: []byte(`{}`)})
	ds := inst.(*Datasource)
	if ds.logger == nil || ds.uid != "u1" {
		t.Errorf("want logger and uid set, got %+v", ds)
	}
}
