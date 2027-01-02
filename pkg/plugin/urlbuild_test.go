package plugin

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

func mustManifest(t testing.TB, raw string) *manifest.Manifest {
	t.Helper()
	m, err := manifest.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func testVars(m *manifest.Manifest, instanceURL string, params map[string]any, config map[string]any, secrets map[string]string) vars {
	settings := settingsWith(config, secrets)
	settings.URL, settings.AuthType = instanceURL, "none"
	return vars{
		params:   params,
		settings: settings,
		used:     &models.UsedSet{},
		manifest: m,
		from:     time.Unix(0, 0),
		to:       time.Unix(60, 0),
	}
}

// settingsWith returns connection settings with values for connection fields:
// config holds the readable ones, secrets the secret ones.
func settingsWith(config map[string]any, secrets map[string]string) *models.PluginSettings {
	stored := make(map[string]string, len(secrets))
	for key, value := range secrets {
		stored["config."+key] = value
	}
	s := &models.PluginSettings{Config: config}
	s.SetSecrets(stored)
	return s
}

func TestRequestURL(t *testing.T) {
	tests := []struct {
		name     string
		url      string // manifest url object
		instance string
		path     string
		query    string // manifest request.query object
		params   map[string]any
		config   map[string]any
		want     string
		wantErr  string
	}{
		{name: "base path and request path", instance: "https://api.example.com/v1", path: "/users", want: "https://api.example.com/v1/users"},
		{name: "trailing slash on base", instance: "https://api.example.com/v1/", path: "/users", want: "https://api.example.com/v1/users"},
		{name: "no base path", instance: "https://api.example.com", path: "/users", want: "https://api.example.com/users"},
		{name: "empty request path", instance: "https://api.example.com/v1", path: "", want: "https://api.example.com/v1"},
		{name: "root request path", instance: "https://api.example.com/v1", path: "/", want: "https://api.example.com/v1/"},
		{name: "fragment on base is dropped", instance: "https://api.example.com/v1#frag", path: "/a", want: "https://api.example.com/v1/a"},
		{name: "base query is kept", instance: "https://api.example.com/v1?tenant=a", path: "/a", want: "https://api.example.com/v1/a?tenant=a"},
		{name: "value with space encoded once", instance: "https://api.example.com", path: "/items/${id}", params: map[string]any{"id": "a b"}, want: "https://api.example.com/items/a%20b"},
		{name: "value with slash stays one segment", instance: "https://api.example.com", path: "/items/${id}", params: map[string]any{"id": "a/b"}, want: "https://api.example.com/items/a%2Fb"},
		{name: "value with query and fragment chars", instance: "https://api.example.com", path: "/items/${id}", params: map[string]any{"id": "x?y=1#z"}, want: "https://api.example.com/items/x%3Fy=1%23z"},
		{name: "unicode value", instance: "https://api.example.com", path: "/items/${id}", params: map[string]any{"id": "café"}, want: "https://api.example.com/items/caf%C3%A9"},
		{name: "query values encoded", instance: "https://api.example.com", path: "/s", query: `{"q":"${q}"}`, params: map[string]any{"q": "a&b=c d"}, want: "https://api.example.com/s?q=a%26b%3Dc+d"},
		{name: "multi-value query param repeats", instance: "https://api.example.com", path: "/s", query: `{"id":"${id}"}`, params: map[string]any{"id": []any{"1", "2"}}, want: "https://api.example.com/s?id=1&id=2"},
		{name: "dot-dot value", instance: "https://api.example.com/v1", path: "/items/${id}", params: map[string]any{"id": ".."}, wantErr: ". or .."},
		{name: "dot value", instance: "https://api.example.com/v1", path: "/items/${id}", params: map[string]any{"id": "."}, wantErr: ". or .."},
		{name: "dot-dot hidden behind encoded slash", instance: "https://api.example.com/v1", path: "/items/${id}", params: map[string]any{"id": "../../admin"}, wantErr: ". or .."},
		{name: "dot-dot hidden behind backslash", instance: "https://api.example.com/v1", path: "/items/${id}", params: map[string]any{"id": "..\\admin"}, wantErr: ". or .."},
		{name: "empty value leaves an empty segment", instance: "https://api.example.com", path: "/teams/${team}/users", wantErr: "empty segment"},
		{name: "input mode without URL", instance: "", path: "/a", wantErr: "set the URL"},
		{name: "file scheme", instance: "file:///etc/passwd", path: "/a", wantErr: "set the URL"},
		{name: "gopher scheme", instance: "gopher://internal:70", path: "/a", wantErr: "scheme \"gopher\" is not allowed"},
		{name: "static URL", url: `{"type":"static","value":"https://static.example.com/api"}`, instance: "https://ignored.example.com", path: "/a", want: "https://static.example.com/api/a"},
		{name: "template URL", url: `{"type":"template","value":"https://${config.stack}.grafana.net"}`, path: "/api/health", config: map[string]any{"stack": "my-stack"}, want: "https://my-stack.grafana.net/api/health"},
		{name: "template value can't change host", url: `{"type":"template","value":"https://${config.stack}.grafana.net"}`, path: "/a", config: map[string]any{"stack": "evil.com#"}, wantErr: "config.stack can't be used in the base URL"},
		{name: "template value can't add userinfo", url: `{"type":"template","value":"https://${config.stack}.grafana.net"}`, path: "/a", config: map[string]any{"stack": "evil.com@x"}, wantErr: "can't be used in the base URL"},
		{name: "template value can't add a port", url: `{"type":"template","value":"https://${config.stack}.grafana.net"}`, path: "/a", config: map[string]any{"stack": "x:8080"}, wantErr: "not valid"},
		{name: "template value can't add a path", url: `{"type":"template","value":"https://${config.stack}.grafana.net"}`, path: "/a", config: map[string]any{"stack": "evil.com/x"}, wantErr: "can't be used in the base URL"},
		{name: "template value can't be encoded", url: `{"type":"template","value":"https://${config.stack}.grafana.net"}`, path: "/a", config: map[string]any{"stack": "evil.com%2f"}, wantErr: "can't be used in the base URL"},
		{name: "template with missing value", url: `{"type":"template","value":"https://${config.stack}.grafana.net"}`, path: "/a", wantErr: "fill in config.stack"},
		{name: "template host and port", url: `{"type":"template","value":"http://${config.stack}/api"}`, path: "/a", config: map[string]any{"stack": "127.0.0.1:8080"}, want: "http://127.0.0.1:8080/api/a"},
		{name: "template value can't change scheme", url: `{"type":"template","value":"${config.stack}://api.example.com"}`, path: "/a", config: map[string]any{"stack": "ftp"}, wantErr: "scheme \"ftp\" is not allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			urlJSON := tt.url
			if urlJSON == "" {
				urlJSON = `{"type":"input"}`
			}
			query := tt.query
			if query == "" {
				query = "{}"
			}
			raw := `{"name":"t","url":` + urlJSON + `,"connection":{"fields":[{"key":"stack"}]},
				"queries":[{"id":"q","params":[{"key":"id"},{"key":"q"},{"key":"team"}],"request":{"path":` + jsonString(tt.path) + `,"query":` + query + `}}]}`
			m := mustManifest(t, raw)
			params := tt.params
			if params == nil {
				params = map[string]any{}
			}
			u, err := requestURL(m, m.Queries[0].HTTPRequest(), testVars(m, tt.instance, params, tt.config, nil))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("requestURL() error = %v, want containing %q (url %v)", err, tt.wantErr, u)
				}
				return
			}
			if err != nil {
				t.Fatalf("requestURL() unexpected error: %v", err)
			}
			if got := u.String(); got != tt.want {
				t.Fatalf("requestURL() = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestTemplateURLErrorDoesNotQuoteTheValue(t *testing.T) {
	m := mustManifest(t, `{"name":"t","url":{"type":"template","value":"https://${config.key}.example.com"},
		"connection":{"fields":[{"key":"key"}]},"queries":[{"id":"q","request":{"path":"/"}}]}`)
	_, err := requestURL(m, m.Queries[0].HTTPRequest(), testVars(m, "", map[string]any{}, map[string]any{"key": "s3cr3t/value"}, nil))
	if err == nil || strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("expected an error without the value, got %v", err)
	}
}

func TestBuildRequestRejectsUnsafeMethodsAndHeaders(t *testing.T) {
	m := mustManifest(t, `{"name":"t","queries":[{"id":"q","request":{"path":"/"}}]}`)
	v := testVars(m, "https://api.example.com", map[string]any{}, nil, nil)
	tests := map[string]manifest.Request{
		"method": {Method: "DELETE", Path: "/"},
		"header": {Path: "/", Headers: map[string]string{"Host": "internal"}},
	}
	for name, r := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := buildRequest(t.Context(), m, &r, v); err == nil {
				t.Fatalf("buildRequest accepted an unsafe %s", name)
			}
		})
	}
	req, err := buildRequest(t.Context(), m, &manifest.Request{Method: "post", Path: "/x", Body: `{"a":1}`}, v)
	if err != nil || req.Method != "POST" || req.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("POST request: %v %+v", err, req)
	}
}

func jsonString(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}

// FuzzRequestURL checks that no param value can move a request off the
// connection's scheme, host, port or base path (SEC-FR-03, SEC-NFR-05).
func FuzzRequestURL(f *testing.F) {
	for _, seed := range []string{"a", "..", "../x", "a/b", "%2e%2e", "x?y#z", "a b", "@evil.com", "\\..\\", "", "//evil.com", "é"} {
		f.Add(seed, seed)
	}
	m := mustManifest(f, `{"name":"t","queries":[{"id":"q","params":[{"key":"p"},{"key":"q"}],
		"request":{"path":"/items/${p}/detail","query":{"q":"${q}"}}}]}`)
	f.Fuzz(func(t *testing.T, p, q string) {
		u, err := requestURL(m, m.Queries[0].HTTPRequest(), testVars(m, "https://api.example.com:8443/v1", map[string]any{"p": p, "q": q}, nil, nil))
		if err != nil {
			return
		}
		if u.Scheme != "https" || u.Host != "api.example.com:8443" || u.User != nil {
			t.Fatalf("target changed: %s", u)
		}
		if !strings.HasPrefix(u.EscapedPath(), "/v1/items/") || !strings.HasSuffix(u.EscapedPath(), "/detail") {
			t.Fatalf("path escaped the template: %s", u.EscapedPath())
		}
		reparsed, err := url.Parse(u.String())
		if err != nil || reparsed.Host != u.Host || reparsed.Query().Get("q") != q && q != "" {
			t.Fatalf("round trip changed the request: %s (%v)", u, err)
		}
	})
}
