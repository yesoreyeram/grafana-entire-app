package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

func newTestDatasource(t *testing.T, serverURL string, definition string) *Datasource {
	t.Helper()
	jsonData, _ := json.Marshal(map[string]any{"definition": definition, "authMode": "bearer"})
	inst, err := NewDatasource(context.Background(), backend.DataSourceInstanceSettings{
		URL:                     serverURL,
		JSONData:                jsonData,
		DecryptedSecureJSONData: map[string]string{"token": "t0ken"},
	})
	if err != nil {
		t.Fatalf("new datasource: %v", err)
	}
	return inst.(*Datasource)
}

const def = `{
  "name": "demo", "version": 2,
  "guardrails": { "allowedHosts": ["127.0.0.1"], "allowInsecureHTTP": true, "paths": ["/items"] },
  "params": { "kind": { "type": "enum", "values": ["a", "b"] } },
  "queryTypes": [ {
    "id": "items", "params": ["kind"],
    "request": { "path": "/items", "query": { "kind": "${kind}" } },
    "frame": { "rows": "$.items[*]", "fields": [ { "name": "value", "path": "$.v", "type": "number" } ] }
  } ]
}`

func TestQueryData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[{"v":1},{"v":2}]}`))
	}))
	defer srv.Close()
	ds := newTestDatasource(t, srv.URL, def)

	resp, err := ds.QueryData(context.Background(), &backend.QueryDataRequest{
		Queries: []backend.DataQuery{
			{RefID: "A", QueryType: "items", JSON: []byte(`{"params":{"kind":"a"}}`), TimeRange: backend.TimeRange{From: time.Now().Add(-time.Hour), To: time.Now()}},
			{RefID: "B", QueryType: "items", JSON: []byte(`{"params":{"kind":"zzz"}}`), TimeRange: backend.TimeRange{From: time.Now().Add(-time.Hour), To: time.Now()}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	a := resp.Responses["A"]
	if a.Error != nil || len(a.Frames) != 1 || a.Frames[0].Rows() != 2 {
		t.Fatalf("A: %+v", a)
	}
	if a.Frames[0].Meta.ExecutedQueryString == "" {
		t.Error("executed request not recorded for the inspector")
	}
	b := resp.Responses["B"]
	if b.Error == nil || b.Status != backend.StatusBadRequest {
		t.Fatalf("B should fail validation: %+v", b)
	}
}

func TestCheckHealthReportsLintErrors(t *testing.T) {
	ds := newTestDatasource(t, "https://example.com", `{"name":"x","guardrails":{"allowedHosts":[],"paths":[]},"queryTypes":[]}`)
	res, _ := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
	if res.Status != backend.HealthStatusError {
		t.Fatalf("expected an error, got %+v", res)
	}
}
