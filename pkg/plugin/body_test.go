package plugin

import (
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

const bodyManifest = `{"name":"t",
	"connection":{"fields":[{"key":"region","type":"string","default":"eu"},{"key":"size","type":"number","default":5},{"key":"token","type":"secret","placement":{"body":true}}]},
	"queries":[{"id":"q","params":[{"key":"name"},{"key":"limit","type":"number"},{"key":"tags","type":"multiselect"}],
	"request":{"method":"POST","path":"/search","body":%q}}]}`

func bodyOf(t *testing.T, tmpl string, params map[string]any, secrets map[string]string) map[string]any {
	t.Helper()
	m := mustManifest(t, strings.Replace(bodyManifest, "%q", jsonString(tmpl), 1))
	v := testVars(m, "https://api.example.com", params, map[string]any{}, secrets)
	v.query = &m.Queries[0]
	req, err := buildRequest(t.Context(), m, m.Queries[0].HTTPRequest(), v)
	if err != nil {
		t.Fatalf("buildRequest() error = %v", err)
	}
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("body %q is not JSON: %v", raw, err)
	}
	return got
}

// TestBuildRequestBodyCannotBeInjected covers SEC-FR-10: a param value can't
// close a string or add a field, in either position.
func TestBuildRequestBodyCannotBeInjected(t *testing.T) {
	const tmpl = `{"q":"name:${name}","exact":${name}}`
	for _, value := range []string{
		`x", "role": "admin`,
		`x\`,
		"a\nb",
		`</script>`,
		`\u0022`,
		`1, "role": "admin"`,
	} {
		t.Run(value, func(t *testing.T) {
			got := bodyOf(t, tmpl, map[string]any{"name": value}, nil)
			want := map[string]any{"q": "name:" + value, "exact": value}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("body = %#v, want %#v", got, want)
			}
		})
	}
}

func TestBuildRequestBodyWholeValues(t *testing.T) {
	tmpl := `{"limit":${limit},"tags":${tags},"name":${name},"from":${__from:ms},"to":"${__to}",` +
		`"region":${config.region},"size":${config.size},"token":"${config.token}"}`
	tests := []struct {
		name   string
		params map[string]any
		want   map[string]any
	}{
		{
			name:   "typed values",
			params: map[string]any{"limit": "10", "tags": []any{"a", "b"}, "name": "n"},
			want: map[string]any{"limit": float64(10), "tags": []any{"a", "b"}, "name": "n",
				"from": float64(0), "to": "1970-01-01T00:01:00Z", "region": "eu", "size": float64(5), "token": "s\"t"},
		},
		{
			name:   "missing values are null; non-numeric text stays a string",
			params: map[string]any{"limit": "ten"},
			want: map[string]any{"limit": "ten", "tags": nil, "name": nil,
				"from": float64(0), "to": "1970-01-01T00:01:00Z", "region": "eu", "size": float64(5), "token": "s\"t"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := bodyOf(t, tmpl, tt.params, map[string]string{"token": `s"t`})
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("body = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestBuildRequestRefusesAnUnsafeBodyTemplate(t *testing.T) {
	// Parse refuses this template; a manifest stored before SEC-FR-10 can
	// still carry one, so the runtime checks too.
	m := mustManifest(t, `{"name":"t","queries":[{"id":"q","params":[{"key":"k"}],"request":{"path":"/"}}]}`)
	v := testVars(m, "https://api.example.com", map[string]any{"k": "key"}, nil, nil)
	_, err := buildRequest(t.Context(), m, &manifest.Request{Method: "POST", Path: "/", Body: `{${k}:1}`}, v)
	if err == nil || !strings.Contains(err.Error(), "request body must be JSON") {
		t.Fatalf("buildRequest() error = %v, want a body template error", err)
	}
}

func TestRedactHidesJSONEscapedSecrets(t *testing.T) {
	d := newDS(t, "", map[string]any{}, map[string]string{"token": `p"a\ss&<`})
	body := `{"token":"` + manifest.EscapeJSONString(`p"a\ss&<`) + `"}`
	if got := d.redact(body); got != `{"token":"***"}` {
		t.Fatalf("redact() = %q", got)
	}
}
