package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

const typedManifest = `{
  "name": "demo",
  "connection": { "fields": [
    { "key": "region", "label": "Region", "type": "select", "options": ["eu", "us"], "default": "eu" },
    { "key": "pageSize", "type": "number" },
    { "key": "token", "type": "secret" }
  ] },
  "health": { "path": "/health" },
  "queries": [{
    "id": "items",
    "params": [
      { "key": "limit", "label": "Limit", "type": "number", "default": 10 },
      { "key": "status", "type": "select", "options": ["open", "closed"] },
      { "key": "tags", "type": "multiselect", "options": ["a", "b"] },
      { "key": "q" }
    ],
    "request": { "path": "/${config.region}/items", "query": { "limit": "${limit}", "status": "${status}" } }
  }]
}`

func TestCheckParamValues(t *testing.T) {
	m := mustManifest(t, typedManifest)
	qt, _ := m.Query("items")
	tests := []struct {
		name      string
		params    map[string]any
		variables []string
		wantErr   string
	}{
		{"valid values", map[string]any{"limit": "5", "status": "open", "tags": []any{"a", "b"}, "q": "x"}, nil, ""},
		{"default number", map[string]any{"limit": float64(10)}, nil, ""},
		{"empty values are left to the required check", map[string]any{"limit": "", "status": ""}, nil, ""},
		{"number text is refused", map[string]any{"limit": "ten"}, nil, `query "items": param "Limit" must be a number, not "ten"`},
		{"unknown option", map[string]any{"status": "deleted"}, nil, `param "status" must be one of the options, not "deleted"`},
		{"unknown multiselect option", map[string]any{"tags": []any{"a", "z"}}, nil, `param "tags" must be one of the options, not "z"`},
		{"dashboard variable skips options", map[string]any{"status": "deleted", "tags": []any{"z"}}, []string{"status", "tags"}, ""},
		{"dashboard variable still needs a number", map[string]any{"limit": "lots"}, []string{"limit"}, `param "Limit" must be a number`},
		{"variable list only covers its own keys", map[string]any{"status": "deleted"}, []string{"tags"}, `param "status" must be one of the options`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertErr(t, checkParamValues(qt, tt.params, tt.variables), tt.wantErr)
		})
	}
}

func TestCheckConnectionFields(t *testing.T) {
	m := mustManifest(t, typedManifest)
	tests := []struct {
		name    string
		config  map[string]any
		secrets map[string]string
		wantErr string
	}{
		{"valid values", map[string]any{"region": "us", "pageSize": "50"}, nil, ""},
		{"default option", map[string]any{}, nil, ""},
		{"option dropped by the manifest", map[string]any{"region": "apac"}, nil, `connection field "Region" must be one of the options, not "apac": change it in this connection's settings`},
		{"number saved through the API", map[string]any{"pageSize": "many"}, nil, `connection field "pageSize" must be a number, not "many"`},
		{"secret values are not checked or quoted", map[string]any{}, map[string]string{"token": "not-a-number"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			settings := &models.PluginSettings{Config: tt.config, SecretConfig: tt.secrets}
			if settings.SecretConfig == nil {
				settings.SecretConfig = map[string]string{}
			}
			err := checkConnectionFields(m, vars{settings: settings, manifest: m})
			assertErr(t, err, tt.wantErr)
		})
	}
}

// Values that don't fit their type never reach the upstream, from a panel,
// an alert rule or an API call alike (MAN-FR-19).
func TestQueryRefusesValuesThatDontFitTheirType(t *testing.T) {
	var calls atomic.Int32
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`[{"id":1}]`))
	}))
	defer srv.Close()
	tests := []struct {
		name    string
		config  map[string]any
		query   string
		wantErr string
	}{
		{"valid", map[string]any{"region": "us"}, `{"queryId":"items","params":{"limit":"5","status":"open"}}`, ""},
		{"bad number", map[string]any{}, `{"queryId":"items","params":{"limit":"5; DROP"}}`, `param "Limit" must be a number`},
		{"unknown option", map[string]any{}, `{"queryId":"items","params":{"status":"deleted"}}`, `param "status" must be one of the options`},
		{"option from a dashboard variable", map[string]any{}, `{"queryId":"items","params":{"status":"archived"},"variableParams":["status"]}`, ""},
		{"bad connection field", map[string]any{"region": "../admin"}, `{"queryId":"items"}`, `connection field "Region" must be one of the options`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls.Store(0)
			ds := newDS(t, srv.URL, map[string]any{"config": tt.config}, nil)
			ds.source = staticSource{mustManifest(t, typedManifest)}
			res := run(t, ds, tt.query)
			assertErr(t, res.Error, tt.wantErr)
			if tt.wantErr == "" {
				if calls.Load() != 1 {
					t.Fatalf("the upstream was called %d times, want once", calls.Load())
				}
				return
			}
			if calls.Load() != 0 {
				t.Fatalf("the upstream was called %d times (path %s) for a refused value", calls.Load(), gotPath)
			}
			if res.Status != backend.StatusBadRequest {
				t.Fatalf("status = %d, want %d", res.Status, backend.StatusBadRequest)
			}
		})
	}
}

func TestHealthCheckRefusesFieldValues(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
	}))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{"config": map[string]any{"pageSize": "lots"}}, nil)
	ds.source = staticSource{mustManifest(t, typedManifest)}

	res, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != backend.HealthStatusError || !strings.Contains(res.Message, `connection field "pageSize" must be a number`) {
		t.Fatalf("health = %+v, want a refused field value", res)
	}
	if calls.Load() != 0 {
		t.Fatal("the health request was sent")
	}
}

// Save & test of a sql connection checks its connection fields before it
// connects: a bad value is reported without dialing the database.
func TestSQLHealthChecksConnectionFields(t *testing.T) {
	ds := newDS(t, "", map[string]any{
		"host": "db.example.com", "database": "shop", "username": "reader",
		"config": map[string]any{"rows": "all"},
	}, nil)
	ds.source = staticSource{mustManifest(t, `{"schemaVersion":1,"kind":"sql","driver":"postgres","name":"demo",
		"connection":{"fields":[{"key":"rows","type":"number"}]},
		"queries":[{"id":"q","sql":"SELECT ${config.rows}"}]}`)}

	res, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != backend.HealthStatusError || !strings.Contains(res.Message, `connection field "rows" must be a number, not "all"`) {
		t.Fatalf("health = %+v, want a refused field value", res)
	}
	if ds.sql.db != nil {
		t.Error("a pool was opened for a connection with a bad field value")
	}
}

// The JSON body turns a number param's text into a JSON number with the same
// grammar the value check uses, so a value that passes is never sent as text.
func TestTypedUsesTheNumberGrammar(t *testing.T) {
	tests := []struct {
		in         string
		wantNumber bool
	}{
		{" 5 ", true},
		{"1e3", true},
		{"01", false},
		{"\u00a05", false},
	}
	for _, tt := range tests {
		_, isNumber := typed(manifest.InputNumber, tt.in).(json.Number)
		if isNumber != tt.wantNumber {
			t.Errorf("typed(number, %q) is a number: %v, want %v", tt.in, isNumber, tt.wantNumber)
		}
	}
}
