package plugin

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// The short secrets below are chosen so withheldMessage and
// shortSecretWarning can't contain them by chance.
const (
	oneByteSecret = "#"
	twoByteSecret = "Zq"
)

func TestRedactWithholdsTextWhenASecretIsShort(t *testing.T) {
	slots := []struct {
		name     string
		jsonData map[string]any
		secure   func(secret string) map[string]string
	}{
		{"api key", map[string]any{"authType": "apiKey"}, func(s string) map[string]string { return map[string]string{"apiKey": s} }},
		{"token", map[string]any{"authType": "bearer"}, func(s string) map[string]string { return map[string]string{"token": s} }},
		{"password", map[string]any{"authType": "basic", "username": "reader"}, func(s string) map[string]string { return map[string]string{"password": s} }},
		{"secret field", map[string]any{}, func(s string) map[string]string { return map[string]string{"config.tenant": s} }},
		{"next to a long secret", map[string]any{"authType": "apiKey"}, func(s string) map[string]string {
			return map[string]string{"apiKey": "long-enough-key", "config.tenant": s}
		}},
	}
	forms := []struct {
		name   string
		encode func(string) string
	}{
		{"raw", func(s string) string { return s }},
		{"query-escaped", url.QueryEscape},
		{"path-escaped", url.PathEscape},
	}
	for _, slot := range slots {
		for _, secret := range []string{oneByteSecret, twoByteSecret} {
			for _, form := range forms {
				t.Run(slot.name+"/"+secret+"/"+form.name, func(t *testing.T) {
					ds := newDS(t, "", maps.Clone(slot.jsonData), slot.secure(secret))
					got := ds.redact(`upstream said: bad credential "` + form.encode(secret) + `"`)
					if got != withheldMessage {
						t.Fatalf("redact() = %q, want the withheld message", got)
					}
				})
			}
		}
	}
}

func TestRedactKeepsEmptyTextAndIgnoresEmptySecrets(t *testing.T) {
	short := newDS(t, "", map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": twoByteSecret})
	if got := short.redact(""); got != "" {
		t.Errorf("redact(\"\") = %q, want empty: an empty value has nothing to hide", got)
	}
	unset := newDS(t, "", map[string]any{}, map[string]string{"apiKey": "", "config.tenant": ""})
	if got := unset.redact("plain message"); got != "plain message" {
		t.Errorf("redact() = %q, want it unchanged: empty secrets are not short secrets", got)
	}
}

func TestRedactHidesTheCredentialFormsThePluginSends(t *testing.T) {
	const (
		user     = "reader"
		password = "s3cret+pass/word"
		token    = "tok-123456"
		apiKey   = "k&y=1 2"
	)
	basic := basicCredential(user, password)
	tests := []struct {
		name     string
		jsonData map[string]any
		secure   map[string]string
		text     string
		leaked   string
	}{
		{"basic header value", map[string]any{"authType": "basic", "username": user}, map[string]string{"password": password},
			"echo: Authorization=Basic " + basic, basic},
		{"basic value without prefix", map[string]any{"authType": "basic", "username": user}, map[string]string{"password": password},
			`{"auth":"` + basic + `"}`, basic},
		{"basic value query-escaped", map[string]any{"authType": "basic", "username": user}, map[string]string{"password": password},
			"https://api.example.com/?echo=" + url.QueryEscape(basic), url.QueryEscape(basic)},
		{"bearer header value", map[string]any{"authType": "bearer"}, map[string]string{"token": token},
			"echo: Authorization=Bearer " + token, token},
		{"api key header", map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": apiKey},
			"echo: X-Api-Key=" + apiKey, apiKey},
		{"api key query", map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": apiKey},
			"https://api.example.com/items?key=" + url.QueryEscape(apiKey), url.QueryEscape(apiKey)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ds := newDS(t, "", tt.jsonData, tt.secure)
			got := ds.redact(tt.text)
			if strings.Contains(got, tt.leaked) || !strings.Contains(got, masked) {
				t.Fatalf("redact(%q) = %q, want %q replaced by %s", tt.text, got, tt.leaked, masked)
			}
		})
	}
}

// echoAuthServer answers 401 with the Authorization header it received, as
// some upstreams do in their error bodies.
func echoAuthServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"rejected ` + r.Header.Get("Authorization") + ` key=` + r.URL.Query().Get("key") + `"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestQueryErrorsHideEchoedCredentials(t *testing.T) {
	srv := echoAuthServer(t)
	ds := newDS(t, srv.URL, map[string]any{"authType": "basic", "username": "reader"}, map[string]string{"password": "long-password"})
	ds.source = staticSource{mustManifest(t, `{"name":"demo","auth":{"types":["basic"]},"queries":[{"id":"q","request":{"path":"/"}}]}`)}

	res := run(t, ds, `{"queryId":"q"}`)
	if res.Error == nil {
		t.Fatal("want an upstream error")
	}
	msg := res.Error.Error()
	if strings.Contains(msg, basicCredential("reader", "long-password")) || !strings.Contains(msg, "Basic ***") {
		t.Fatalf("error = %q, want the echoed Basic credential redacted", msg)
	}
}

func TestQueryErrorsAreWithheldForShortSecrets(t *testing.T) {
	srv := echoAuthServer(t)
	ds := newDS(t, srv.URL, map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": twoByteSecret})
	ds.source = staticSource{mustManifest(t, `{"name":"demo","auth":{"types":["apiKey"],"apiKey":{"in":"query","name":"key"}},
		"queries":[{"id":"q","request":{"path":"/"}}]}`)}

	res := run(t, ds, `{"queryId":"q"}`)
	if res.Error == nil || res.Error.Error() != withheldMessage {
		t.Fatalf("error = %v, want the withheld message", res.Error)
	}
	if res.Status != backend.StatusBadGateway {
		t.Errorf("status = %d, want %d: the status still names the error class", res.Status, backend.StatusBadGateway)
	}
	raw, err := res.Frames[0].MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "key="+twoByteSecret) {
		t.Fatalf("request summary leaks the short key: %s", raw)
	}
}

func TestHealthWithShortSecrets(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer ok.Close()
	failing := echoAuthServer(t)
	m := `{"name":"demo","auth":{"types":["apiKey"],"apiKey":{"in":"query","name":"key"}},"health":{"path":"/"},"queries":[{"id":"q","request":{"path":"/"}}]}`

	tests := []struct {
		name       string
		url        string
		apiKey     string
		wantStatus backend.HealthStatus
		check      func(t *testing.T, msg string)
	}{
		{"passing check warns", ok.URL, twoByteSecret, backend.HealthStatusOk, func(t *testing.T, msg string) {
			if !strings.HasPrefix(msg, "Connected to ") || !strings.HasSuffix(msg, shortSecretWarning) {
				t.Errorf("message = %q, want the result followed by the short secret warning", msg)
			}
		}},
		{"failing check withholds", failing.URL, twoByteSecret, backend.HealthStatusError, func(t *testing.T, msg string) {
			if msg != withheldMessage {
				t.Errorf("message = %q, want the withheld message", msg)
			}
		}},
		{"long secrets don't warn", ok.URL, "long-enough-key", backend.HealthStatusOk, func(t *testing.T, msg string) {
			if strings.Contains(msg, shortSecretWarning) {
				t.Errorf("message = %q, want no warning", msg)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ds := newDS(t, tt.url, map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": tt.apiKey})
			ds.source = staticSource{mustManifest(t, m)}
			res, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if res.Status != tt.wantStatus {
				t.Fatalf("status = %v, want %v (%s)", res.Status, tt.wantStatus, res.Message)
			}
			tt.check(t, res.Message)
		})
	}
}

func TestShortSecretIsLoggedOnConfigure(t *testing.T) {
	ds, logger := loggedDS(t, "http://127.0.0.1")
	ds.settings.SecretConfig["tenant"] = twoByteSecret
	ds.logConfigured(context.Background())
	e := logger.only(t, "Connection has a secret shorter than 3 characters; error details are withheld")
	if e.level != "warn" || e.fields["datasourceUid"] != "conn-uid" {
		t.Errorf("unexpected line %+v", e)
	}
}
