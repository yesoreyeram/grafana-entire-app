package plugin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// authorizationManifest sends the Authorization header HEADERS from its query
// and its health check.
const authorizationManifest = `{"name":"demo","auth":AUTH,
	"connection":{"fields":[{"key":"sig","default":"s1"}]},
	"health":{"path":"/a","headers":HEADERS},
	"queries":[{"id":"q","request":{"path":"/a","headers":HEADERS}}]}`

// A revision published before the publish rule can still have two writers for
// the header: the request is refused instead of one replacing the other
// (AUTH-BIND-12). Everything with one writer is sent.
func TestAuthorizationHeaderHasOneWriter(t *testing.T) {
	const template = `{"authorization":"Token ${config.sig}"}`
	tests := map[string]struct {
		auth, headers string
		jsonData      map[string]any
		secure        map[string]string
		want          string // the header the upstream gets; empty when refused
	}{
		"bearer and a template": {`{"types":["bearer"]}`, template, map[string]any{"authType": "bearer"}, map[string]string{"token": "tok-123"}, ""},
		"basic and a template":  {`{"types":["basic"]}`, template, map[string]any{"authType": "basic", "username": "bob"}, map[string]string{"password": "pw-123"}, ""},
		"API key and a template": {`{"types":["apiKey"],"apiKey":{"name":"Authorization"}}`, template,
			map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": "key-123"}, ""},
		"two spellings in the manifest": {`{}`, `{"Authorization":"a","authorization":"b"}`, map[string]any{}, nil, ""},
		"only a template, though bearer is offered": {`{"types":["bearer"]}`, template,
			map[string]any{"authType": "none"}, map[string]string{"token": "tok-123"}, "Token s1"},
		"only an API key": {`{"types":["apiKey"],"apiKey":{"name":"Authorization"}}`, `{}`,
			map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": "key-123"}, "key-123"},
		"only bearer":                {`{"types":["bearer"]}`, `{}`, map[string]any{"authType": "bearer"}, map[string]string{"token": "tok-123"}, "Bearer tok-123"},
		"basic without a password":   {`{"types":["basic"]}`, `{}`, map[string]any{"authType": "basic", "username": "bob"}, nil, "Basic Ym9iOg=="},
		"bearer without a token yet": {`{"types":["bearer"]}`, `{}`, map[string]any{"authType": "bearer"}, nil, "Bearer"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var got []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = append(got, r.Header.Get("Authorization"))
				_, _ = w.Write([]byte(`[]`))
			}))
			defer srv.Close()
			m, err := manifest.ParseStored(strings.NewReplacer("AUTH", tt.auth, "HEADERS", tt.headers).Replace(authorizationManifest))
			if err != nil {
				t.Fatal(err)
			}
			ds := newDS(t, srv.URL, tt.jsonData, tt.secure)
			ds.source = staticSource{m}

			res := run(t, ds, `{"queryId":"q"}`)
			if tt.want != "" {
				if res.Error != nil || len(got) != 1 || got[0] != tt.want {
					t.Fatalf("error = %v, upstream got %q; want %q", res.Error, got, tt.want)
				}
				return
			}
			if res.Error == nil || res.Error.Error() != errAuthorizationConflict.Error() || res.Status != backend.StatusBadRequest {
				t.Errorf("query = %v (%d), want the conflict as a bad request", res.Error, res.Status)
			}
			health, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
			if err != nil || health.Status != backend.HealthStatusError || health.Message != errAuthorizationConflict.Error() {
				t.Errorf("health = %+v, %v; want the conflict", health, err)
			}
			if len(got) != 0 {
				t.Errorf("the upstream got %d requests, want none", len(got))
			}
		})
	}
}

// A request whose Authorization header didn't come through setHeader with the
// credential its source reads is never sent (AUTH-BIND-12).
func TestUnrecordedAuthorizationIsNotSent(t *testing.T) {
	tests := map[string]struct {
		creds *requestCredentials
		token bool // a bearer token was read
		sent  bool
	}{
		"no record of the request":          {nil, false, false},
		"no source":                         {&requestCredentials{}, true, false},
		"auth without reading a credential": {&requestCredentials{authorization: authorizationFromAuth}, false, false},
		"API key without reading it":        {&requestCredentials{authorization: authorizationFromAPIKey}, true, false},
		"a template next to a credential":   {&requestCredentials{authorization: authorizationFromTemplate}, true, false},
		"auth":                              {&requestCredentials{authorization: authorizationFromAuth}, true, true},
		"a template":                        {&requestCredentials{authorization: authorizationFromTemplate}, false, true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			hits := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits++
				_, _ = w.Write([]byte(`[]`))
			}))
			defer srv.Close()
			ctx := context.Background()
			if tt.creds != nil {
				ctx = withRequestCredentials(ctx, tt.creds)
			}
			if tt.token {
				useToken(t, &tt.creds.used, carriedSecret)
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+carriedSecret)
			_, err = doJSON(srv.Client(), req, 1<<10, hideBody)
			if tt.sent {
				if err != nil || hits != 1 {
					t.Fatalf("error = %v, hits = %d; want it sent", err, hits)
				}
				return
			}
			if !errors.Is(err, errCredentialUnbound) || hits != 0 {
				t.Errorf("error = %v, hits = %d; want it refused before it is sent", err, hits)
			}
			if err != nil && strings.Contains(err.Error(), carriedSecret) {
				t.Errorf("the error quotes the credential: %v", err)
			}
		})
	}
}
