package plugin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/config"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// staticSource stands in for the registry in tests.
type staticSource struct{ m *manifest.Manifest }

func (s staticSource) Resolve(_ context.Context, name string, _ bool) (Resolved, error) {
	if _, err := NameFromSettings(name); err != nil {
		return Resolved{}, err
	}
	return Resolved{Manifest: s.m}, nil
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

// newDS is a connection to url over testManifest with the test dependencies.
func newDS(t *testing.T, url string, jsonData map[string]any, secure map[string]string) *Datasource {
	t.Helper()
	return newDSWith(t, testDeps(t), url, jsonData, secure)
}

// newDSWith is newDS with the dependencies d; its manifest is testManifest.
func newDSWith(t *testing.T, d deps, url string, jsonData map[string]any, secure map[string]string) *Datasource {
	t.Helper()
	if _, ok := jsonData["manifest"]; !ok {
		jsonData["manifest"] = "demo"
	}
	m, err := manifest.Parse(testManifest)
	if err != nil {
		t.Fatal(err)
	}
	d.source = staticSource{m}
	return newTestDatasource(t, d, url, jsonData, secure)
}

// registryEditor is the user the manifest editor's Test tab runs as: the
// only role that may run drafts (SEC-FR-09).
var registryEditor = &backend.User{Login: "admin", Role: "Admin"}

// run runs one query as a registry editor.
func run(t *testing.T, ds *Datasource, queryJSON string) backend.DataResponse {
	t.Helper()
	return runAs(t, ds, registryEditor, nil, queryJSON)
}

// runAs runs one query as user, with the request headers Grafana sets.
func runAs(t *testing.T, ds *Datasource, user *backend.User, headers map[string]string, queryJSON string) backend.DataResponse {
	t.Helper()
	resp, err := ds.QueryData(context.Background(), &backend.QueryDataRequest{
		PluginContext: backend.PluginContext{User: user},
		Headers:       headers,
		Queries: []backend.DataQuery{{
			RefID: "A", JSON: []byte(queryJSON), TimeRange: backend.TimeRange{From: time.Now().Add(-time.Hour), To: time.Now()},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return resp.Responses["A"]
}

// inspectedError runs one query as the inspect route does for a registry
// editor and returns its error, which quotes the upstream (SEC-INSP-10).
func inspectedError(t *testing.T, ds *Datasource, queryJSON string) string {
	t.Helper()
	q := backend.DataQuery{RefID: "A", JSON: []byte(queryJSON), TimeRange: backend.TimeRange{From: time.Now().Add(-time.Hour), To: time.Now()}}
	res := ds.safeQuery(context.Background(), q, queryRun{access: requestAccess{user: registryEditor}, inspection: &inspection{bodies: ds.bodyPreviewer()}})
	if res.Error == nil {
		t.Fatal("the inspected query succeeded, want an error")
	}
	return res.Error.Error()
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
	if res.Status != backend.HealthStatusError || !strings.Contains(res.Message, "no manifest") {
		t.Fatalf("expected a missing manifest error, got %+v", res)
	}
}

func TestRegistryResolvesLiveManifestAndDraft(t *testing.T) {
	var calls int
	grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/api/plugins/"+AppID+"/settings" || r.Header.Get("Authorization") != "Bearer sa-token" {
			t.Errorf("unexpected registry request %s %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"jsonData":{"registry":{"manifests":{
			"demo":{"name":"demo",
				"current":{"revision":3,"manifest":` + testManifest + `},
				"draft":{"manifest":{"name":"demo","queries":[{"id":"draftonly","request":{"path":"/x"}}]}}},
			"legacy":{"versions":[{"version":1,"manifest":{"name":"legacy","queries":[{"id":"q","request":{"path":"/"}}]}},{"version":2,"manifest":{"name":"legacy","queries":[{"id":"q2","request":{"path":"/"}}]}}]},
			"unpublished":{"name":"unpublished","draft":{"manifest":{"name":"unpublished","queries":[{"id":"q","request":{"path":"/"}}]}}}
		}}}}`))
	}))
	defer grafana.Close()
	ctx := config.WithGrafanaConfig(context.Background(), config.NewGrafanaCfg(map[string]string{
		config.AppURL:          grafana.URL,
		config.AppClientSecret: "sa-token",
	}))
	now := time.Now()
	reg := newGrafanaRegistry()
	reg.now = func() time.Time { return now }

	m, err := reg.Resolve(ctx, "demo", false)
	if err != nil || m.Manifest.Queries[0].ID != "users" || m.Revision != 3 {
		t.Fatalf("resolve current: %v %+v", err, m)
	}
	if _, err := reg.Resolve(ctx, "demo@7", false); err != nil || calls != 1 {
		t.Fatalf("expected a cache hit (old name@version refs still work), calls=%d err=%v", calls, err)
	}
	now = now.Add(cacheTTL + time.Second)
	if _, err := reg.Resolve(ctx, "demo", false); err != nil || calls != 2 {
		t.Fatalf("expected a refetch after the TTL, calls=%d err=%v", calls, err)
	}
	d, err := reg.Resolve(ctx, "demo", true)
	if err != nil || d.Manifest.Queries[0].ID != "draftonly" || d.Revision != 0 {
		t.Fatalf("resolve draft: %v %+v", err, d)
	}
	legacy, err := reg.Resolve(ctx, "legacy", false)
	if err != nil || legacy.Manifest.Queries[0].ID != "q2" || legacy.Revision != 2 {
		t.Fatalf("resolve legacy versions: %v %+v", err, legacy)
	}
	if _, err := reg.Resolve(ctx, "unpublished", false); err == nil || !strings.Contains(err.Error(), "not been published") {
		t.Fatalf("expected an unpublished error, got %v", err)
	}
	if _, err := reg.Resolve(context.Background(), "demo-x", false); err == nil {
		t.Fatal("expected an error without a service account token")
	}
}

func TestURLModes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"path":"` + r.URL.Path + `"}`))
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	cases := map[string]struct {
		url      string
		instance string
		config   map[string]any
		want     string
	}{
		"input":             {`{"type":"input"}`, srv.URL + "/base", nil, "/base/stats"},
		"static":            {`{"type":"static","value":"` + srv.URL + `/v1"}`, "https://ignored.example", nil, "/v1/stats"},
		"template":          {`{"type":"template","value":"http://${config.host}/${config.tenant}"}`, "", map[string]any{"host": host, "tenant": "acme"}, "/acme/stats"},
		"template defaults": {`{"type":"template","value":"http://${config.host}/${config.tenant}"}`, "", map[string]any{"host": host}, "/public/stats"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			raw := `{"name":"u","url":` + c.url + `,"connection":{"fields":[{"key":"host"},{"key":"tenant","default":"public"}]},
				"queries":[{"id":"q","request":{"path":"/stats"}}]}`
			m, err := manifest.Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			d := testDeps(t)
			d.source = staticSource{m}
			ds := newTestDatasource(t, d, c.instance, map[string]any{"manifest": "u", "config": c.config}, nil)
			res := run(t, ds, `{"queryId":"q"}`)
			if res.Error != nil {
				t.Fatalf("query failed: %v", res.Error)
			}
			got, _ := res.Frames[0].Fields[0].ConcreteAt(0)
			if got != c.want {
				t.Fatalf("request path = %v, want %s", got, c.want)
			}
		})
	}
}

func TestAuthTypeMustBeAllowedByManifest(t *testing.T) {
	cases := map[string]struct {
		authType string
		wantErr  string
	}{
		"none is always allowed":  {"none", ""},
		"allowed type":            {"basic", ""},
		"type the manifest omits": {"bearer", `auth type "bearer" is not allowed by manifest "demo" (allowed: none, basic, apiKey)`},
		"unknown type":            {"digest", `auth type "digest" is not allowed`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var calls int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				_, _ = w.Write([]byte(`[]`))
			}))
			defer srv.Close()
			ds := newDS(t, srv.URL, map[string]any{"authType": c.authType}, map[string]string{"token": "tok-secret"})

			res := run(t, ds, `{"queryId":"raw"}`)
			if c.wantErr == "" {
				if res.Error != nil {
					t.Fatalf("unexpected error: %v", res.Error)
				}
				return
			}
			if res.Error == nil || !strings.Contains(res.Error.Error(), c.wantErr) {
				t.Fatalf("error = %v, want containing %q", res.Error, c.wantErr)
			}
			if calls != 0 {
				t.Fatal("a request was sent with a disallowed auth type")
			}
		})
	}
}

func TestHealthCheckRefusesDisallowedAuthType(t *testing.T) {
	ds := newDS(t, "http://127.0.0.1:1", map[string]any{"authType": "bearer"}, nil)
	ds.source = staticSource{mustManifest(t, `{"name":"demo","health":{"path":"/"},"queries":[{"id":"q","request":{"path":"/"}}]}`)}

	res, _ := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
	if res.Status != backend.HealthStatusError || !strings.Contains(res.Message, "not allowed") {
		t.Fatalf("expected a disallowed auth error, got %+v", res)
	}
}

func TestQueryErrorsAreRedacted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"bad key ` + r.URL.Query().Get("key") + `"}`))
	}))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": "query-secret"})
	ds.source = staticSource{mustManifest(t, `{"name":"demo","auth":{"types":["apiKey"],"apiKey":{"in":"query","name":"key"}},
		"queries":[{"id":"q","request":{"path":"/"}}]}`)}

	if res := run(t, ds, `{"queryId":"q"}`); res.Error == nil || strings.Contains(res.Error.Error(), "query-secret") {
		t.Fatalf("error = %v, want one without the key", res.Error)
	}
	if detail := inspectedError(t, ds, `{"queryId":"q"}`); strings.Contains(detail, "query-secret") || !strings.Contains(detail, "bad key ***") {
		t.Fatalf("detail = %q, want it redacted", detail)
	}
}

func TestRuntimeIsSelectedByKind(t *testing.T) {
	sqlManifest := `{"schemaVersion":1,"kind":"sql","driver":"postgres","name":"demo","queries":[{"id":"q","sql":"SELECT 1"}]}`
	ds := newDS(t, "", map[string]any{"host": "db.example.com", "database": "shop", "username": "reader"}, nil)
	// A driver a newer manifest format may name but this build can't run.
	m := mustManifest(t, sqlManifest)
	m.Driver = "oracle"
	ds.source = staticSource{m}

	want := "uses the oracle driver, which this version of Entire can't run yet: supported sql drivers are clickhouse, mssql, mysql, postgres"
	if res := run(t, ds, `{"queryId":"q"}`); res.Error == nil || !strings.Contains(res.Error.Error(), want) {
		t.Fatalf("query: error = %v, want %q", res.Error, want)
	}
	res, _ := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
	if res.Status != backend.HealthStatusError || !strings.Contains(res.Message, want) {
		t.Fatalf("health = %+v, want %q", res, want)
	}
}

// Save & test validates a sql connection's settings for the manifest's driver
// on the server (SQL-FR-02) and connects through the host policy (SQL-NFR-06)
// before running SELECT 1.
func TestSQLHealthValidatesConnectionSettings(t *testing.T) {
	sqlManifest := `{"schemaVersion":1,"kind":"sql","driver":"postgres","name":"demo","queries":[{"id":"q","sql":"SELECT 1"}]}`
	tests := []struct {
		name     string
		jsonData map[string]any
		want     []string
	}{
		{"missing host", map[string]any{}, []string{"invalid connection settings: host is required"}},
		{"bad port", map[string]any{"host": "db", "port": 70000, "database": "shop", "username": "r"}, []string{"port must be"}},
		{"bad row limit", map[string]any{"host": "db", "database": "shop", "username": "r", "rowLimit": -1}, []string{"row limit must be"}},
		{
			"metadata address refused by the host policy",
			map[string]any{"host": "169.254.169.254", "database": "shop", "username": "reader", "tlsMode": "disable"},
			[]string{"blocked by the Entire host policy", "link-local or cloud metadata address"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ds := newDS(t, "", tt.jsonData, map[string]string{"password": "pw-secret"})
			ds.source = staticSource{mustManifest(t, sqlManifest)}
			res, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if res.Status != backend.HealthStatusError {
				t.Fatalf("status = %v, want error", res.Status)
			}
			for _, w := range tt.want {
				if !strings.Contains(res.Message, w) {
					t.Errorf("message %q does not contain %q", res.Message, w)
				}
			}
			if strings.Contains(res.Message, "pw-secret") {
				t.Errorf("message leaks the password: %q", res.Message)
			}
		})
	}
}
