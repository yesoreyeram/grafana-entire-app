package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// staticSource stands in for the registry in tests.
type staticSource struct{ m *manifest.Manifest }

func (s staticSource) Resolve(_ context.Context, ref string) (*manifest.Manifest, error) {
	if _, _, err := ParseRef(ref); err != nil {
		return nil, err
	}
	return s.m, nil
}

const testManifest = `{
  "name": "demo",
  "auth": { "types": ["basic", "apiKey"], "apiKey": { "in": "header", "name": "X-Api-Key" } },
  "connection": { "fields": [ { "key": "team", "type": "string" } ] },
  "queries": [
    {
      "id": "users",
      "params": [ { "key": "role", "type": "multiselect", "options": ["admin", "viewer"] } ],
      "request": { "path": "/teams/${config.team}/users", "query": { "role": "${role}", "since": "${__from:ms}" } },
      "frame": { "rows": "$.users", "fields": [
        { "name": "name", "path": "$.name" },
        { "name": "logins", "path": "$.logins", "type": "number" },
        { "name": "seen", "path": "$.last_seen", "type": "time" }
      ] }
    },
    { "id": "raw", "request": { "path": "/stats" } }
  ]
}`

func newDS(t *testing.T, url string, jsonData map[string]any, secure map[string]string) *Datasource {
	t.Helper()
	if _, ok := jsonData["manifestRef"]; !ok {
		jsonData["manifestRef"] = "demo@1"
	}
	b, _ := json.Marshal(jsonData)
	inst, _ := NewDatasource(context.Background(), backend.DataSourceInstanceSettings{URL: url, JSONData: b, DecryptedSecureJSONData: secure})
	ds := inst.(*Datasource)
	m, err := manifest.Parse(testManifest)
	if err != nil {
		t.Fatal(err)
	}
	ds.source = staticSource{m}
	return ds
}

func run(t *testing.T, ds *Datasource, queryJSON string) backend.DataResponse {
	t.Helper()
	resp, err := ds.QueryData(context.Background(), &backend.QueryDataRequest{Queries: []backend.DataQuery{{
		RefID: "A", JSON: []byte(queryJSON), TimeRange: backend.TimeRange{From: time.Now().Add(-time.Hour), To: time.Now()},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return resp.Responses["A"]
}

func TestQueryWithBasicAuthAndMapping(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "bob" || p != "pw" {
			t.Errorf("basic auth missing: %v %v %v", u, p, ok)
		}
		if r.URL.Path != "/teams/core/users" || strings.Join(r.URL.Query()["role"], ",") != "admin,viewer" {
			t.Errorf("unexpected request %s", r.URL)
		}
		_, _ = w.Write([]byte(`{"users":[{"name":"ann","logins":3,"last_seen":"2026-12-01T10:00:00Z"}]}`))
	}))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{"authType": "basic", "username": "bob", "config": map[string]any{"team": "core"}}, map[string]string{"password": "pw"})

	res := run(t, ds, `{"queryId":"users","params":{"role":["admin","viewer"]}}`)
	if res.Error != nil || res.Frames[0].Rows() != 1 || len(res.Frames[0].Fields) != 3 {
		t.Fatalf("unexpected response: %+v", res)
	}
}

func TestQueryWithAPIKeyAndInferredColumns(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "k1" {
			t.Errorf("api key header missing")
		}
		_, _ = w.Write([]byte(`[{"a":1,"b":"x"},{"a":2,"b":"y"}]`))
	}))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": "k1"})

	res := run(t, ds, `{"queryId":"raw"}`)
	if res.Error != nil || res.Frames[0].Rows() != 2 || res.Frames[0].Fields[0].Name != "a" {
		t.Fatalf("unexpected response: %+v", res)
	}
}

func TestMissingManifestRefIsReported(t *testing.T) {
	inst, _ := NewDatasource(context.Background(), backend.DataSourceInstanceSettings{JSONData: []byte(`{}`)})
	res, _ := inst.(*Datasource).CheckHealth(context.Background(), &backend.CheckHealthRequest{})
	if res.Status != backend.HealthStatusError || !strings.Contains(res.Message, "no manifest version") {
		t.Fatalf("expected a missing manifest error, got %+v", res)
	}
}

func TestRegistryResolvesFromAppSettings(t *testing.T) {
	var calls int
	grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/api/plugins/"+AppID+"/settings" || r.Header.Get("Authorization") != "Bearer sa-token" {
			t.Errorf("unexpected registry request %s %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"jsonData":{"registry":{"manifests":{"demo":{"name":"demo","versions":[
			{"version":1,"manifest":` + testManifest + `},
			{"version":2,"manifest":{"name":"demo","queries":[{"id":"v2only","request":{"path":"/x"}}]}}
		]}}}}}`))
	}))
	defer grafana.Close()
	ctx := backend.WithGrafanaConfig(context.Background(), backend.NewGrafanaCfg(map[string]string{
		backend.AppURL:          grafana.URL,
		backend.AppClientSecret: "sa-token",
	}))
	reg := newGrafanaRegistry()

	m, err := reg.Resolve(ctx, "demo@2")
	if err != nil || m.Queries[0].ID != "v2only" {
		t.Fatalf("resolve v2: %v %+v", err, m)
	}
	if _, err := reg.Resolve(ctx, "demo@2"); err != nil || calls != 1 {
		t.Fatalf("expected the version to be cached, calls=%d err=%v", calls, err)
	}
	if _, err := reg.Resolve(ctx, "demo@9"); err == nil || !strings.Contains(err.Error(), "no version 9") {
		t.Fatalf("expected missing version error, got %v", err)
	}
	if _, err := reg.Resolve(context.Background(), "demo@1"); err == nil {
		t.Fatal("expected an error without a service account token")
	}
}

func TestBearerAuthAndRedaction(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok123" {
			t.Errorf("bearer header missing: %q", r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"a":1}`))
	}))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{"authType": "bearer", "manifestRef": "demo@3", "config": map[string]any{"team": "core"}}, map[string]string{"token": "tok123", "config.team": "s3cret-team"})

	res := run(t, ds, `{"queryId":"users"}`)
	if res.Error != nil {
		t.Fatalf("unexpected error: %v", res.Error)
	}
	meta := res.Frames[0].Meta
	if strings.Contains(meta.ExecutedQueryString, "s3cret-team") || !strings.Contains(meta.ExecutedQueryString, "***") {
		t.Errorf("secret config not redacted: %s", meta.ExecutedQueryString)
	}
	if meta.Custom.(map[string]any)["manifest"] != "demo@3" {
		t.Errorf("manifest ref missing from frame meta")
	}
}
