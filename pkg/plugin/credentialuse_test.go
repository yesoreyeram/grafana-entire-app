package plugin

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

// carriedSecret is the credential every connection of these tests holds.
const carriedSecret = "carried-s3cret"

// credentialManifest offers every way a request can carry a credential. Its
// query and its health check send the same REQUEST.
const credentialManifest = `{"name":"demo","auth":{"types":["basic","bearer","apiKey"],"apiKey":{"in":"APIKEYIN","name":"X-Key"}},
	"connection":{"fields":[{"key":"tenant","type":"secret","placement":{"headers":["X-Tenant"],"query":["tenant"],"body":true}}]},
	"health":REQUEST,
	"queries":[{"id":"q","request":REQUEST}]}`

// credentialCase is one way a request carries a credential.
type credentialCase struct {
	apiKeyIn string // default "header"
	request  string // default a plain GET
	jsonData map[string]any
	secure   map[string]string
	userInfo *url.Userinfo // part of the connection's URL
}

func (c credentialCase) manifest(t *testing.T) *manifest.Manifest {
	t.Helper()
	apiKeyIn, request := c.apiKeyIn, c.request
	if apiKeyIn == "" {
		apiKeyIn = "header"
	}
	if request == "" {
		request = `{"path":"/start"}`
	}
	raw := strings.NewReplacer("APIKEYIN", apiKeyIn, "REQUEST", request).Replace(credentialManifest)
	if strings.Contains(request, "Authorization") {
		raw = strings.Replace(raw, `"basic","bearer",`, "", 1) // they set that header too
	}
	return mustManifest(t, raw)
}

func credentialCases(t *testing.T) map[string]credentialCase {
	t.Helper()
	tenant := map[string]string{"config.tenant": carriedSecret}
	cert, key := clientKeyPair(t)
	return map[string]credentialCase{
		"basic":            {jsonData: map[string]any{"authType": "basic", "username": "bob"}, secure: map[string]string{"password": carriedSecret}},
		"bearer POST":      {jsonData: map[string]any{"authType": "bearer"}, secure: map[string]string{"token": carriedSecret}, request: `{"method":"POST","path":"/start","body":"{\"tenant\":1}"}`},
		"API key header":   {jsonData: map[string]any{"authType": "apiKey"}, secure: map[string]string{"apiKey": carriedSecret}},
		"API key in query": {jsonData: map[string]any{"authType": "apiKey"}, secure: map[string]string{"apiKey": carriedSecret}, apiKeyIn: "query"},
		"secret in header": {jsonData: map[string]any{}, secure: tenant, request: `{"path":"/start","headers":{"X-Tenant":"${config.tenant}"}}`},
		"secret in query":  {jsonData: map[string]any{}, secure: tenant, request: `{"path":"/start","query":{"tenant":"${config.tenant}"}}`},
		"secret in body":   {jsonData: map[string]any{}, secure: tenant, request: `{"method":"POST","path":"/start","body":"{\"tenant\":\"${config.tenant}\"}"}`},
		"client certificate": {
			jsonData: map[string]any{"tlsAuth": true},
			secure:   map[string]string{"tlsClientCert": cert, "tlsClientKey": key},
		},
		"user info in the URL": {jsonData: map[string]any{}, userInfo: url.UserPassword("bob", carriedSecret)},
		"Authorization template": {
			jsonData: map[string]any{"authType": "none"},
			request:  `{"path":"/start","headers":{"Authorization":"Token typed-by-the-author"}}`,
		},
	}
}

// clientKeyPair returns a PEM certificate and key; the test server's own pair
// saves generating one.
func clientKeyPair(t *testing.T) (cert, key string) {
	t.Helper()
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	pair := srv.TLS.Certificates[0]
	der, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	encode := func(kind string, b []byte) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: b}))
	}
	return encode("CERTIFICATE", pair.Certificate[0]), encode("PRIVATE KEY", der)
}

// redirectOnce redirects /start to target and passes every other path to next.
func redirectOnce(t *testing.T, status int, target string, next http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/start" {
			next.ServeHTTP(w, r)
			return
		}
		http.Redirect(w, r, target, status)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// AUTH-SEC-08: a request that carries a credential follows no redirect, of any
// status, to the same origin or another, from a query or Save & test, and the
// refusal quotes neither the credential nor the redirect's URL.
func TestCredentialBearingRequestFollowsNoRedirect(t *testing.T) {
	statuses := []int{
		http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect,
	}
	for name, c := range credentialCases(t) {
		for _, status := range statuses {
			for _, sameOrigin := range []bool{true, false} {
				where := "another origin"
				if sameOrigin {
					where = "same origin"
				}
				t.Run(name+"/"+http.StatusText(status)+"/"+where, func(t *testing.T) {
					target := newRecorder(t)
					location := "/tenant-b?next=issued-t0ken"
					if !sameOrigin {
						location = target.srv.URL + location
					}
					origin := mustURL(t, redirectOnce(t, status, location, target.srv.Config.Handler).URL)
					origin.User = c.userInfo
					ds := newDS(t, origin.String(), c.jsonData, c.secure)
					ds.source = staticSource{c.manifest(t)}

					if res := run(t, ds, `{"queryId":"q"}`); res.Error == nil || res.Error.Error() != redirectRefusal {
						t.Errorf("query error = %v, want %q", res.Error, redirectRefusal)
					}
					if detail := inspectedError(t, ds, `{"queryId":"q"}`); detail != errCredentialRedirect.Error() {
						t.Errorf("detail = %q, want %q", detail, errCredentialRedirect)
					}
					health, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
					if err != nil || health.Status != backend.HealthStatusError || health.Message != redirectRefusal {
						t.Errorf("health = %+v, %v; want %q", health, err, redirectRefusal)
					}
					if n := target.hits.Load(); n != 0 {
						t.Errorf("the redirect's target received %d requests, want none", n)
					}
				})
			}
		}
	}
}

// A request that carries no credential is still redirected, also when its
// connection holds one that the request doesn't use.
func TestRequestWithoutCredentialFollowsRedirects(t *testing.T) {
	for name, secure := range map[string]map[string]string{
		"no secret stored":     nil,
		"unused secret stored": {"config.tenant": carriedSecret, "token": carriedSecret},
	} {
		t.Run(name, func(t *testing.T) {
			target := newRecorder(t)
			origin := redirectOnce(t, http.StatusFound, "/moved", target.srv.Config.Handler)
			ds := newDS(t, origin.URL, map[string]any{"authType": "none"}, secure)
			ds.source = staticSource{credentialCase{}.manifest(t)}

			if res := run(t, ds, `{"queryId":"q"}`); res.Error != nil || target.hits.Load() != 1 {
				t.Fatalf("error = %v, hits = %d; want the redirect followed", res.Error, target.hits.Load())
			}
		})
	}
}

// An empty optional secret sends nothing, so it doesn't stop a redirect.
func TestUnsetSecretFieldIsNotACredential(t *testing.T) {
	target := newRecorder(t)
	origin := redirectOnce(t, http.StatusFound, "/moved", target.srv.Config.Handler)
	ds := newDS(t, origin.URL, map[string]any{}, nil)
	ds.source = staticSource{credentialCase{request: `{"path":"/start","headers":{"X-Tenant":"${config.tenant}"}}`}.manifest(t)}

	if res := run(t, ds, `{"queryId":"q"}`); res.Error != nil || target.hits.Load() != 1 {
		t.Fatalf("error = %v, hits = %d; want the redirect followed", res.Error, target.hits.Load())
	}
}

// useToken reads a bearer token the way setAuth does.
func useToken(t *testing.T, used *models.UsedSet, token string) {
	t.Helper()
	s := &models.PluginSettings{}
	s.SetSecrets(map[string]string{"token": token})
	if _, err := s.Token.Use(used, models.PositionAuthorization); err != nil {
		t.Fatal(err)
	}
}

func TestCarriesCredential(t *testing.T) {
	recorded := func(carried bool) context.Context {
		creds := &requestCredentials{}
		if carried {
			useToken(t, &creds.used, carriedSecret)
		}
		return withRequestCredentials(context.Background(), creds)
	}
	tests := []struct {
		name   string
		ctx    context.Context
		url    string
		header string
		want   bool
	}{
		{"nothing recorded as carried", recorded(false), "https://api.example.com", "", false},
		{"a credential recorded", recorded(true), "https://api.example.com", "", true},
		{"no record at all", context.Background(), "https://api.example.com", "", true},
		{"a nil record", withRequestCredentials(context.Background(), nil), "https://api.example.com", "", true},
		{"an unrecorded Authorization header", recorded(false), "https://api.example.com", "Bearer abc", true},
		{"user info in the URL", recorded(false), "https://bob@api.example.com", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(tt.ctx, http.MethodGet, tt.url, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tt.header != "" {
				req.Header.Set("Authorization", tt.header)
			}
			if got := carriesCredential(req); got != tt.want {
				t.Errorf("carriesCredential() = %v, want %v", got, tt.want)
			}
		})
	}
}
