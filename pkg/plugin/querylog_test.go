package plugin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// logEntry is one line a levelLogger recorded, with its fields by key.
type logEntry struct {
	level  string
	msg    string
	fields map[string]any
}

// levelLogger records every line with its level and fields.
type levelLogger struct {
	mu      sync.Mutex
	entries []logEntry
}

func (l *levelLogger) Debug(msg string, args ...any) { l.add("debug", msg, args) }
func (l *levelLogger) Info(msg string, args ...any)  { l.add("info", msg, args) }
func (l *levelLogger) Warn(msg string, args ...any)  { l.add("warn", msg, args) }
func (l *levelLogger) Error(msg string, args ...any) { l.add("error", msg, args) }

func (l *levelLogger) add(level, msg string, args []any) {
	fields := map[string]any{}
	for i := 0; i+1 < len(args); i += 2 {
		fields[fmt.Sprint(args[i])] = args[i+1]
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, logEntry{level: level, msg: msg, fields: fields})
}

// only returns the single line with the message, failing the test otherwise.
func (l *levelLogger) only(t *testing.T, msg string) logEntry {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	var found []logEntry
	for _, e := range l.entries {
		if e.msg == msg {
			found = append(found, e)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want one %q line, got %d: %+v", msg, len(found), l.entries)
	}
	return found[0]
}

func (l *levelLogger) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return fmt.Sprint(l.entries)
}

// revisionSource serves a manifest at a published revision; the draft has none.
type revisionSource struct {
	m        *manifest.Manifest
	revision int
}

func (s revisionSource) Resolve(_ context.Context, _ string, draft bool) (Resolved, error) {
	if draft {
		return Resolved{Manifest: s.m}, nil
	}
	return Resolved{Manifest: s.m, Revision: s.revision}, nil
}

const logSecret = "k1-log-secret"

// loggedDS is a connection at revision 7 with an API key, a fixed clock that
// advances 25 ms per reading, and a recording logger. A query that calls the
// upstream reads the clock four times (query start, request sent, response
// read, query end), so it logs 75 ms in all and 25 ms upstream (TST-NFR-02).
func loggedDS(t *testing.T, url string) (*Datasource, *levelLogger) {
	t.Helper()
	ds := newDS(t, url, map[string]any{"authType": "apiKey", "config": map[string]any{"team": "core"}}, map[string]string{"apiKey": logSecret})
	ds.source = revisionSource{m: ds.source.(staticSource).m, revision: 7}
	ds.uid = "conn-uid"
	logger := &levelLogger{}
	ds.logger = logger
	tick := time.Unix(0, 0)
	ds.now = func() time.Time {
		tick = tick.Add(25 * time.Millisecond)
		return tick
	}
	return ds, logger
}

func TestQueryLogLine(t *testing.T) {
	const bodyMarker = "upstream-body-text"
	tests := []struct {
		name       string
		query      string
		upstream   int
		wantLevel  string
		wantMsg    string
		wantStatus int
		wantFields map[string]any
		absent     []string
	}{
		{
			name: "success is debug with the request detail", query: `{"queryId":"raw"}`, upstream: http.StatusOK,
			wantLevel: "debug", wantMsg: "Query succeeded", wantStatus: 200,
			wantFields: map[string]any{"manifest": "demo", "revision": 7, "queryId": "raw", "kind": "http", "draft": false, "upstreamStatus": 200, "durationMs": 75.0, "upstreamMs": 25.0},
			absent:     []string{"errorSource", "error"},
		},
		{
			name: "upstream failure is a downstream warning without the body", query: `{"queryId":"raw"}`, upstream: http.StatusInternalServerError,
			wantLevel: "warn", wantMsg: "Query failed", wantStatus: int(backend.StatusBadGateway),
			wantFields: map[string]any{"errorSource": "downstream", "upstreamStatus": 500, "revision": 7, "durationMs": 75.0, "upstreamMs": 25.0},
			absent:     []string{"error"},
		},
		{
			name: "unknown query is a warning", query: `{"queryId":"nope"}`, upstream: http.StatusOK,
			wantLevel: "warn", wantMsg: "Query failed", wantStatus: int(backend.StatusBadRequest),
			wantFields: map[string]any{"queryId": "nope", "manifest": "demo", "errorSource": "downstream"},
			absent:     []string{"upstreamStatus", "error"},
		},
		{
			name: "draft has no revision", query: `{"queryId":"raw","draft":true}`, upstream: http.StatusOK,
			wantLevel: "debug", wantMsg: "Query succeeded", wantStatus: 200,
			wantFields: map[string]any{"revision": 0, "draft": true, "durationMs": 75.0, "upstreamMs": 25.0},
		},
		{
			name: "invalid query JSON is a warning", query: `{`, upstream: http.StatusOK,
			wantLevel: "warn", wantMsg: "Query failed", wantStatus: int(backend.StatusBadRequest),
			wantFields: map[string]any{"queryId": "", "manifest": ""},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.upstream)
				_, _ = w.Write([]byte(`{"note":"` + bodyMarker + `"}`))
			}))
			defer srv.Close()
			ds, logger := loggedDS(t, srv.URL)

			run(t, ds, tc.query)

			e := logger.only(t, tc.wantMsg)
			if e.level != tc.wantLevel {
				t.Errorf("level %s, want %s", e.level, tc.wantLevel)
			}
			want := map[string]any{"datasourceUid": "conn-uid", "refId": "A", "status": tc.wantStatus, "durationMs": 25.0}
			for k, v := range tc.wantFields {
				want[k] = v
			}
			for k, v := range want {
				if e.fields[k] != v {
					t.Errorf("field %s = %#v, want %#v", k, e.fields[k], v)
				}
			}
			for _, k := range tc.absent {
				if _, ok := e.fields[k]; ok {
					t.Errorf("field %s should be absent: %+v", k, e.fields)
				}
			}
			for _, leak := range []string{logSecret, bodyMarker, srv.URL, "/stats"} {
				if strings.Contains(logger.text(), leak) {
					t.Errorf("log contains %q: %s", leak, logger.text())
				}
			}
		})
	}
}

func TestQueryLogLevelFollowsErrorSource(t *testing.T) {
	tests := []struct {
		name      string
		res       backend.DataResponse
		wantLevel string
		wantError bool
	}{
		{"ok", backend.DataResponse{}, "debug", false},
		{"downstream", backend.ErrDataResponseWithSource(backend.StatusBadGateway, backend.ErrorSourceDownstream, "upstream said "+logSecret), "warn", false},
		{"unset source", backend.ErrDataResponse(backend.StatusBadRequest, "bad input"), "warn", false},
		{"plugin", backend.ErrDataResponseWithSource(backend.StatusInternal, backend.ErrorSourcePlugin, "pool broke near "+logSecret), "error", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ds, logger := loggedDS(t, "http://127.0.0.1")
			ds.logQuery(context.Background(), &queryRecord{refID: "A"}, tc.res, time.Millisecond)
			if len(logger.entries) != 1 || logger.entries[0].level != tc.wantLevel {
				t.Fatalf("want one %s line, got %+v", tc.wantLevel, logger.entries)
			}
			msg, hasError := logger.entries[0].fields["error"]
			if hasError != tc.wantError {
				t.Errorf("error field present=%v, want %v", hasError, tc.wantError)
			}
			if hasError && msg != "pool broke near ***" {
				t.Errorf("plugin error not redacted: %v", msg)
			}
		})
	}
}

func TestFramesCarryManifestRevision(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"a":1}]`))
	}))
	defer srv.Close()
	tests := []struct {
		name         string
		query        string
		wantRevision any
	}{
		{"published", `{"queryId":"raw"}`, 7},
		{"draft", `{"queryId":"raw","draft":true}`, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ds, _ := loggedDS(t, srv.URL)
			res := run(t, ds, tc.query)
			if res.Error != nil || len(res.Frames) != 1 {
				t.Fatalf("query failed: %+v", res)
			}
			custom := res.Frames[0].Meta.Custom.(map[string]any)
			if custom["manifest"] != "demo" || custom["revision"] != tc.wantRevision {
				t.Errorf("custom = %+v, want manifest demo revision %v", custom, tc.wantRevision)
			}
		})
	}
}

func TestOriginCustomForSQLMeta(t *testing.T) {
	meta := sqlMeta(origin{manifest: "pg", revision: 4}, "SELECT 1")
	custom := meta.Custom.(map[string]any)
	if custom["manifest"] != "pg" || custom["revision"] != 4 || custom["draft"] != false {
		t.Errorf("custom = %+v", custom)
	}
	frame := data.NewFrame("")
	mergeMeta(frame, meta)
	if frame.Meta.Custom.(map[string]any)["revision"] != 4 {
		t.Errorf("merged meta lost the revision: %+v", frame.Meta)
	}
}

func TestConnectionLifecycleLogs(t *testing.T) {
	t.Run("configured is info", func(t *testing.T) {
		ds, logger := loggedDS(t, "http://127.0.0.1")
		ds.logConfigured(context.Background())
		e := logger.only(t, "Connection configured")
		if e.level != "info" || e.fields["manifest"] != "demo" || e.fields["datasourceUid"] != "conn-uid" {
			t.Errorf("unexpected line %+v", e)
		}
	})
	t.Run("invalid settings warn, redacted", func(t *testing.T) {
		ds, logger := loggedDS(t, "http://127.0.0.1")
		ds.err = errors.New("timeout " + logSecret + " is not a duration")
		ds.logConfigured(context.Background())
		e := logger.only(t, "Connection settings are invalid")
		if e.level != "warn" || e.fields["error"] != "timeout *** is not a duration" {
			t.Errorf("unexpected line %+v", e)
		}
	})
	t.Run("dispose is info, once", func(t *testing.T) {
		ds, logger := loggedDS(t, "http://127.0.0.1")
		ds.Dispose()
		ds.Dispose()
		if e := logger.only(t, "Connection closed"); e.level != "info" {
			t.Errorf("unexpected line %+v", e)
		}
	})
	t.Run("a bare connection logs nowhere without failing", func(_ *testing.T) {
		(&Datasource{}).Dispose()
	})
}

// ctxLogger is a logger that records which context it was bound to.
type ctxLogger struct {
	log.Logger
	bound *context.Context
}

func (l ctxLogger) FromContext(ctx context.Context) log.Logger {
	*l.bound = ctx
	return l.Logger
}

func TestLogBindsTheRequestContext(t *testing.T) {
	var bound context.Context
	type key struct{}
	ctx := context.WithValue(context.Background(), key{}, "req")
	ds := &Datasource{logger: ctxLogger{Logger: log.New(), bound: &bound}}
	ds.log(ctx).Debug("x")
	if bound == nil || bound.Value(key{}) != "req" {
		t.Error("logger was not bound to the request context")
	}
}
