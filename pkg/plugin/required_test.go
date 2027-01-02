package plugin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

const requiredManifest = `{
  "name": "demo",
  "connection": { "fields": [
    { "key": "tenant", "label": "Tenant", "required": true },
    { "key": "region", "type": "select", "options": ["eu", "us"], "default": "eu", "required": true },
    { "key": "token", "type": "secret", "required": true },
    { "key": "note" }
  ] },
  "health": { "path": "/health" },
  "queries": [{
    "id": "items",
    "params": [
      { "key": "q", "label": "Search", "required": true },
      { "key": "tags", "type": "multiselect", "required": true },
      { "key": "limit", "type": "number", "default": 10, "required": true },
      { "key": "optional" }
    ],
    "request": { "path": "/${config.tenant}/items" }
  }]
}`

func TestCheckRequiredFields(t *testing.T) {
	m := mustManifest(t, requiredManifest)
	tests := []struct {
		name    string
		config  map[string]any
		secrets map[string]string
		wantErr string
	}{
		{"all set; select falls back to its default", map[string]any{"tenant": "acme"}, map[string]string{"token": "s3cret"}, ""},
		{"missing text field is named by its label", map[string]any{}, map[string]string{"token": "s3cret"}, `connection field "Tenant" is required`},
		{"empty text counts as missing", map[string]any{"tenant": ""}, map[string]string{"token": "s3cret"}, `"Tenant" is required`},
		{"missing secret field", map[string]any{"tenant": "acme"}, nil, `connection field "token" is required`},
		{"empty secret counts as missing", map[string]any{"tenant": "acme"}, map[string]string{"token": ""}, `"token" is required`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkRequiredFields(m, testVars(m, "", nil, tt.config, tt.secrets))
			assertErr(t, err, tt.wantErr)
		})
	}
}

func TestCheckRequiredParams(t *testing.T) {
	qt, _ := mustManifest(t, requiredManifest).Query("items")
	tests := []struct {
		name    string
		params  map[string]any
		wantErr string
	}{
		{"all set", map[string]any{"q": "x", "tags": []any{"a"}, "limit": 5.0}, ""},
		{"missing param is named by its label", map[string]any{"tags": []any{"a"}, "limit": 5.0}, `query "items": param "Search" is required`},
		{"empty text", map[string]any{"q": "", "tags": []any{"a"}, "limit": 5.0}, `"Search" is required`},
		{"empty list", map[string]any{"q": "x", "tags": []any{}, "limit": 5.0}, `param "tags" is required`},
		{"list of empty values", map[string]any{"q": "x", "tags": []any{""}, "limit": 5.0}, `param "tags" is required`},
		{"zero is a value", map[string]any{"q": "x", "tags": []any{"a"}, "limit": 0.0}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertErr(t, checkRequiredParams(qt, tt.params), tt.wantErr)
		})
	}
}

func TestQueryRequiresParamsAndFields(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`[{"id":1}]`))
	}))
	defer srv.Close()
	complete := map[string]string{"config.token": "s3cret"}
	tests := []struct {
		name    string
		config  map[string]any
		secrets map[string]string
		query   string
		wantErr string
	}{
		{"defaults fill required params", map[string]any{"tenant": "acme"}, complete, `{"queryId":"items","params":{"q":"x","tags":["a"]}}`, ""},
		{"missing param", map[string]any{"tenant": "acme"}, complete, `{"queryId":"items","params":{"tags":["a"]}}`, `param "Search" is required`},
		{"cleared default", map[string]any{"tenant": "acme"}, complete, `{"queryId":"items","params":{"q":"x","tags":["a"],"limit":""}}`, `param "limit" is required`},
		{"missing field", map[string]any{}, complete, `{"queryId":"items","params":{"q":"x","tags":["a"]}}`, `connection field "Tenant" is required`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls.Store(0)
			ds := newDS(t, srv.URL, map[string]any{"config": tt.config}, tt.secrets)
			ds.source = staticSource{mustManifest(t, requiredManifest)}
			res := run(t, ds, tt.query)
			assertErr(t, res.Error, tt.wantErr)
			if tt.wantErr != "" && calls.Load() != 0 {
				t.Fatalf("the upstream was called %d times for an incomplete query", calls.Load())
			}
			if tt.wantErr != "" && res.Status != backend.StatusBadRequest {
				t.Fatalf("status = %d, want %d", res.Status, backend.StatusBadRequest)
			}
		})
	}
}

func TestHealthCheckRequiresFields(t *testing.T) {
	ds := newDS(t, "http://127.0.0.1:1", map[string]any{"config": map[string]any{"tenant": "acme"}}, nil)
	ds.source = staticSource{mustManifest(t, requiredManifest)}

	res, _ := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
	if res.Status != backend.HealthStatusError || !strings.Contains(res.Message, `connection field "token" is required`) {
		t.Fatalf("expected a missing field error, got %+v", res)
	}
}

func assertErr(t *testing.T, err error, want string) {
	t.Helper()
	switch {
	case want == "" && err != nil:
		t.Fatalf("unexpected error: %v", err)
	case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
		t.Fatalf("error = %v, want containing %q", err, want)
	}
}
