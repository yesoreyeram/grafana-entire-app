package plugin

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

const placedSecret = "placed-secret-value"

// storedManifest reads a revision as the registry does, without the
// placement rules, and checks that publishing it would be refused.
func storedManifest(t *testing.T, raw string) *manifest.Manifest {
	t.Helper()
	if _, err := manifest.Parse(raw); err == nil {
		t.Fatal("Parse() accepted a manifest that misplaces a secret")
	}
	m, err := manifest.ParseStored(raw)
	if err != nil {
		t.Fatalf("ParseStored() error = %v", err)
	}
	return m
}

// A revision published before the rule can still put a secret anywhere. Each
// such query is refused before anything is sent (AUTH-FR-11).
func TestQueryRefusesASecretInAnUndeclaredPosition(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	const (
		noPlacement = `{"key":"k","type":"secret"}`
		everywhere  = `{"key":"k","type":"secret","placement":{"headers":["X-K","Authorization"],"query":["k"],"body":true}}`
	)
	tests := []struct {
		name, url, field, request, want string
	}{
		{"path", "", everywhere, `{"path":"/a/${config.k}"}`, "the URL path"},
		{"base URL", `"url":{"type":"template","value":"https://${config.k}.example.com"},`, everywhere, `{"path":"/a"}`, "the base URL"},
		{"undeclared header", "", noPlacement, `{"path":"/a","headers":{"X-K":"${config.k}"}}`, `header "X-K"`},
		{"another header", "", everywhere, `{"path":"/a","headers":{"X-Other":"v ${config.k}"}}`, `header "X-Other"`},
		{"Authorization", "", everywhere, `{"path":"/a","headers":{"Authorization":"${config.k}"}}`, `header "Authorization"`},
		{"query value", "", noPlacement, `{"path":"/a","query":{"k":"${config.k}"}}`, `query parameter "k"`},
		{"body", "", noPlacement, `{"method":"POST","path":"/a","body":"{\"k\":\"${config.k}\"}"}`, "the request body"},
		{"whole body value", "", noPlacement, `{"method":"POST","path":"/a","body":"{\"k\":${config.k}}"}`, "the request body"},
		{"GET body", "", everywhere, `{"path":"/a","body":"{\"k\":\"${config.k}\"}"}`, "the body of a GET request"},
	}
	for _, tt := range tests {
		for state, secure := range map[string]map[string]string{"set": {"config.k": placedSecret}, "unset": nil} {
			t.Run(tt.name+"/"+state, func(t *testing.T) {
				calls.Store(0)
				ds := newDS(t, srv.URL, map[string]any{}, secure)
				ds.source = staticSource{storedManifest(t, `{"name":"demo",`+tt.url+`"connection":{"fields":[`+tt.field+`]},
					"health":`+tt.request+`,"queries":[{"id":"q","request":`+tt.request+`}]}`)}

				res := run(t, ds, `{"queryId":"q"}`)
				if res.Error == nil {
					t.Fatal("the query ran")
				}
				if res.Status != backend.StatusBadRequest || res.ErrorSource != backend.ErrorSourceDownstream {
					t.Errorf("status = %d from %s, want 400 from downstream", res.Status, res.ErrorSource)
				}
				health, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
				if err != nil || health.Status != backend.HealthStatusError {
					t.Fatalf("health = %+v, %v; want it refused", health, err)
				}
				for where, msg := range map[string]string{"query": res.Error.Error(), "health": health.Message} {
					if !strings.HasPrefix(msg, `secret_position_refused: secret field "k" can't be used in `+tt.want) {
						t.Errorf("%s error = %q, want it to name the field and %s", where, msg, tt.want)
					}
					if strings.Contains(msg, placedSecret) {
						t.Errorf("%s error quotes the secret: %q", where, msg)
					}
				}
				if calls.Load() != 0 {
					t.Errorf("the upstream was called %d times", calls.Load())
				}
			})
		}
	}
}

func TestSQLRefusesASecretWithoutPlacement(t *testing.T) {
	m := storedManifest(t, `{"schemaVersion":1,"kind":"sql","driver":"postgres","name":"demo",
		"connection":{"fields":[{"key":"k","type":"secret"}]},"queries":[{"id":"q","sql":"SELECT ${config.k}"}]}`)
	qt, _ := m.Query("q")
	v := vars{settings: &models.PluginSettings{SecretConfig: map[string]string{"k": placedSecret}}, manifest: m}
	stmt, err := compileSQL(m.Driver, qt, v, 0)
	if !errors.Is(err, errSecretPosition) || !strings.Contains(err.Error(), "the SQL statement") {
		t.Fatalf("compileSQL() = %+v, %v; want the position refused", stmt, err)
	}
	if strings.Contains(err.Error(), placedSecret) {
		t.Fatalf("the error quotes the secret: %v", err)
	}
}

// Only the queries that misplace a secret stop; the rest of an old revision
// keeps running (AUTH-FR-11).
func TestStoredRevisionKeepsItsSafeQueries(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{}, map[string]string{"config.k": placedSecret})
	ds.source = staticSource{storedManifest(t, `{"name":"demo","connection":{"fields":[{"key":"k","type":"secret"}]},
		"queries":[{"id":"safe","request":{"path":"/safe"}},{"id":"leak","request":{"path":"/${config.k}"}}]}`)}

	if res := run(t, ds, `{"queryId":"safe"}`); res.Error != nil {
		t.Errorf("safe query failed: %v", res.Error)
	}
	if res := run(t, ds, `{"queryId":"leak"}`); res.Error == nil {
		t.Error("the query with a secret in its path ran")
	}
	if len(paths) != 1 || paths[0] != "/safe" {
		t.Errorf("upstream saw %v, want only /safe", paths)
	}
}

// The registry loads a published revision without the placement rules, but a
// draft only if it could be published.
func TestRegistryAppliesPlacementToDraftsOnly(t *testing.T) {
	const misplaced = `{"name":"demo","connection":{"fields":[{"key":"k","type":"secret"}]},"queries":[{"id":"q","request":{"path":"/${config.k}"}}]}`
	entries := map[string]struct {
		registry string
		draft    bool
		wantErr  string
	}{
		"published revision":            {`{"current":{"revision":3,"manifest":` + misplaced + `}}`, false, ""},
		"test run without a draft":      {`{"current":{"revision":3,"manifest":` + misplaced + `}}`, true, ""},
		"test run of a misplaced draft": {`{"draft":{"manifest":` + misplaced + `}}`, true, "can't be used in the URL path"},
	}
	for name, tt := range entries {
		t.Run(name, func(t *testing.T) {
			grafana, ctx := newFlakyGrafana(t)
			grafana.body.Store(`{"jsonData":{"registry":{"manifests":{"demo":` + tt.registry + `}}}}`)
			reg, _, _ := newTestRegistry(time.Now())
			_, err := reg.Resolve(ctx, "demo", tt.draft)
			assertErr(t, err, tt.wantErr)
		})
	}
}

// A secret saved for a field that is no longer declared secret has no
// declared position, so changing the type can't send it (AUTH-FR-11). A value
// entered since then is used instead.
func TestSecretOfAFieldThatIsNoLongerSecretIsNeverSent(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Path
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	for name, tt := range map[string]struct {
		config  map[string]any
		want    string
		wantErr string
	}{
		"only the secret":           {nil, "", `connection field "k" still has a value saved as a secret`},
		"a value entered afterward": {map[string]any{"k": "plain"}, "/plain", ""},
	} {
		t.Run(name, func(t *testing.T) {
			got = ""
			ds := newDS(t, srv.URL, map[string]any{"config": tt.config}, map[string]string{"config.k": placedSecret})
			ds.source = staticSource{mustManifest(t, `{"name":"demo","connection":{"fields":[{"key":"k","default":"shared"}]},
				"queries":[{"id":"q","request":{"path":"/${config.k}"}}]}`)}
			res := run(t, ds, `{"queryId":"q"}`)
			assertErr(t, res.Error, tt.wantErr)
			if got != tt.want {
				t.Errorf("upstream path = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestSecretConfigIsReadInOnePlace is the lint rule of AUTH-FR-11: only the
// accessor that checks the position, and the redaction list, read the values.
func TestSecretConfigIsReadInOnePlace(t *testing.T) {
	allowed := map[string]bool{"secret": true, "secrets": true}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			name := "a declaration outside a function"
			if fn, ok := decl.(*ast.FuncDecl); ok {
				name = fn.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "SecretConfig" {
					seen[name] = true
				}
				return true
			})
		}
	}
	for name := range seen {
		if !allowed[name] {
			t.Errorf("%s reads SecretConfig: use vars.secret, which checks where the value goes", name)
		}
	}
	if len(seen) != len(allowed) {
		t.Errorf("SecretConfig is read in %v, want %v: update this test", seen, allowed)
	}
}
