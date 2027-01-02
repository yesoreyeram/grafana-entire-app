package plugin

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

func TestQueryParams(t *testing.T) {
	qt := &manifest.QueryType{ID: "q", Params: []manifest.Input{
		{Key: "role"},
		{Key: "limit", Default: float64(10)},
	}}
	tests := []struct {
		name    string
		given   map[string]any
		want    map[string]any
		wantErr string
	}{
		{name: "defaults only", given: nil, want: map[string]any{"limit": float64(10)}},
		{name: "given overrides default", given: map[string]any{"limit": "5", "role": "admin"}, want: map[string]any{"limit": "5", "role": "admin"}},
		{name: "undeclared key is ignored", given: map[string]any{"role": "a", "stale": "x"}, want: map[string]any{"role": "a", "limit": float64(10)}},
		{name: "connection field key is refused", given: map[string]any{"config.team": []any{"evil"}}, wantErr: `param "config.team" is reserved`},
		{name: "built-in key is refused", given: map[string]any{"__from:ms": "0"}, wantErr: `param "__from:ms" is reserved`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := queryParams(qt, tt.given)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("queryParams() error = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("queryParams() unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("queryParams() = %v, want %v", got, tt.want)
			}
		})
	}
}

// A connection field used as a whole query value can't be replaced through
// the query's params (SEC-FR-11): the multi-value path once read params first.
func TestQueryCannotOverrideConnectionFields(t *testing.T) {
	var gotTeam []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTeam = r.URL.Query()["team"]
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	m, err := manifest.Parse(`{
	  "name": "demo",
	  "connection": { "fields": [ { "key": "team" } ] },
	  "queries": [ { "id": "q", "params": [ { "key": "role" } ],
	    "request": { "path": "/users", "query": { "team": "${config.team}", "role": "${role}" } } } ]
	}`)
	if err != nil {
		t.Fatal(err)
	}
	ds := newDS(t, srv.URL, map[string]any{"config": map[string]any{"team": "core"}}, nil)
	ds.source = staticSource{m}
	viewer := &backend.User{Login: "viewer", Role: "Viewer"}

	for _, key := range []string{"config.team", "__from:ms"} {
		gotTeam = nil
		res := runAs(t, ds, viewer, nil, `{"queryId":"q","params":{"`+key+`":["evil"]}}`)
		if res.Error == nil || res.Status != backend.StatusBadRequest || !strings.Contains(res.Error.Error(), "reserved") {
			t.Fatalf("params[%s]: want a reserved-key refusal, got %+v", key, res)
		}
		if gotTeam != nil {
			t.Fatalf("params[%s]: the request was sent: team=%v", key, gotTeam)
		}
	}

	res := runAs(t, ds, viewer, nil, `{"queryId":"q","params":{"role":"a","removed":"x"}}`)
	if res.Error != nil {
		t.Fatalf("an undeclared, unreserved param must be ignored: %v", res.Error)
	}
	if !reflect.DeepEqual(gotTeam, []string{"core"}) {
		t.Fatalf("team = %v, want the connection's value [core]", gotTeam)
	}
}
