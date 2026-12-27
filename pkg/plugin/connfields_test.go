package plugin

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

// readableSecret is a value stored under a secret field's key in
// jsonData.config, where every datasource reader can see it (AUTH-FR-03).
const readableSecret = "readable-secret-value"

const secretFieldsManifest = `{"schemaVersion":1,"kind":"http","name":"secrets",
	"connection":{"fields":[{"key":"tenant","type":"secret","placement":{"headers":["X-Tenant"],"query":["t"],"body":true}},{"key":"region","default":"eu"}]},
	"queries":[{"id":"q","request":{"method":"POST","path":"/items",
		"headers":{"X-Tenant":"${config.tenant}"},"query":{"t":"${config.tenant}","r":"${config.region}"},
		"body":"{\"tenant\":\"${config.tenant}\"}"}}]}`

func TestConfigValueReadsSecretFieldsOnlyFromSecureSettings(t *testing.T) {
	m := mustManifest(t, secretFieldsManifest)
	cases := []struct {
		name     string
		manifest *manifest.Manifest
		key      string
		config   map[string]any
		secrets  map[string]string
		want     any
	}{
		{name: "secret field from secureJsonData", manifest: m, key: "tenant", secrets: map[string]string{"tenant": "s3cret"}, want: "s3cret"},
		{name: "secure value wins over readable copy", manifest: m, key: "tenant", config: map[string]any{"tenant": readableSecret}, secrets: map[string]string{"tenant": "s3cret"}, want: "s3cret"},
		{name: "secret field ignores jsonData.config", manifest: m, key: "tenant", config: map[string]any{"tenant": readableSecret}, want: nil},
		{name: "empty secure value doesn't fall back", manifest: m, key: "tenant", config: map[string]any{"tenant": readableSecret}, secrets: map[string]string{"tenant": ""}, want: nil},
		{name: "plain field from jsonData.config", manifest: m, key: "region", config: map[string]any{"region": "us"}, want: "us"},
		{name: "plain field default", manifest: m, key: "region", want: "eu"},
		{name: "plain field empty value uses default", manifest: m, key: "region", config: map[string]any{"region": ""}, want: "eu"},
		{name: "undeclared field from jsonData.config", manifest: m, key: "other", config: map[string]any{"other": "x"}, want: "x"},
		{name: "unset field", manifest: m, key: "other", want: nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.secrets == nil {
				c.secrets = map[string]string{}
			}
			v := vars{settings: &models.PluginSettings{Config: c.config, SecretConfig: c.secrets}, manifest: c.manifest}
			pos := manifest.Position{Kind: manifest.PositionHeader, Name: "X-Tenant"}
			if got, err := v.configValue(c.key, pos); err != nil || got != c.want {
				t.Errorf("configValue(%q) = %v, %v; want %v", c.key, got, err, c.want)
			}
			if got, err := v.lookup("config."+c.key, pos); err != nil || got != stringify(c.want) {
				t.Errorf("lookup(config.%s) = %q, %v; want %q", c.key, got, err, stringify(c.want))
			}
		})
	}
}

func TestSQLValueIgnoresReadableSecretField(t *testing.T) {
	m := mustManifest(t, sqlTestManifest)
	qt, _ := m.Query("q")
	v := vars{settings: &models.PluginSettings{Config: map[string]any{"tenant": readableSecret}, SecretConfig: map[string]string{}}, manifest: m}
	if got, ok, err := v.sqlValue(qt)("config.tenant"); err != nil || !ok || got != nil {
		t.Fatalf("config.tenant = %v, %v, %v; want a NULL bind, not the readable value", got, ok, err)
	}
}

// TestReadableSecretIsNeverSent runs a query whose secret field's only value
// is in jsonData.config: the value reaches no header, query value or body.
func TestReadableSecretIsNeverSent(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent = append(sent, fmt.Sprint(r.Header), r.URL.String(), string(body))
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{"config": map[string]any{"tenant": readableSecret}}, nil)
	ds.source = staticSource{mustManifest(t, secretFieldsManifest)}

	res := run(t, ds, `{"queryId":"q"}`)
	if res.Error != nil {
		t.Fatalf("query failed: %v", res.Error)
	}
	if len(sent) == 0 {
		t.Fatal("no request reached the server")
	}
	for _, s := range sent {
		if strings.Contains(s, readableSecret) {
			t.Fatalf("the readable secret was sent: %s", s)
		}
	}
}

func TestRequiredSecretFieldNamesTheIgnoredValue(t *testing.T) {
	m := mustManifest(t, `{"schemaVersion":1,"kind":"http","name":"req",
		"connection":{"fields":[{"key":"token","label":"Tenant token","type":"secret","required":true}]},
		"queries":[{"id":"q","request":{"path":"/"}}]}`)
	cases := []struct {
		name   string
		config map[string]any
		want   string
	}{
		{"missing", nil, `connection field "Tenant token" is required`},
		{"only readable", map[string]any{"token": readableSecret}, `connection field "Tenant token" is a secret: its value in readable settings (jsonData.config) is ignored`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkRequiredFields(m, vars{settings: &models.PluginSettings{Config: c.config, SecretConfig: map[string]string{}}, manifest: m})
			if err == nil || !strings.HasPrefix(err.Error(), c.want) {
				t.Fatalf("err = %v, want prefix %q", err, c.want)
			}
			if strings.Contains(err.Error(), readableSecret) {
				t.Fatalf("the error quotes the value: %v", err)
			}
		})
	}
}

func TestIgnoredSecretFields(t *testing.T) {
	m := mustManifest(t, `{"schemaVersion":1,"kind":"http","name":"s",
		"connection":{"fields":[{"key":"b","type":"secret"},{"key":"a","type":"secret"},{"key":"c","type":"secret"},{"key":"plain"}]},
		"queries":[{"id":"q","request":{"path":"/"}}]}`)
	settings := &models.PluginSettings{
		Config:       map[string]any{"a": "x", "b": "y", "c": "z", "plain": "p"},
		SecretConfig: map[string]string{"c": "entered"},
	}
	if got := strings.Join(ignoredSecretFields(m, settings), ","); got != "a,b" {
		t.Fatalf("ignored = %q, want a,b (c has a secure value, plain isn't secret)", got)
	}
	if got := ignoredSecretFields(nil, settings); got != nil {
		t.Fatalf("ignored without a manifest = %v, want none", got)
	}
}

func TestIgnoredSecretIsLoggedOncePerConnectionByKeyOnly(t *testing.T) {
	logger := &levelLogger{}
	m := mustManifest(t, secretFieldsManifest)
	ds := &Datasource{uid: "ds1", logger: logger, settings: &models.PluginSettings{
		Config: map[string]any{"tenant": readableSecret}, SecretConfig: map[string]string{},
	}}

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ds.noteIgnoredSecrets(context.Background(), m)
		}()
	}
	wg.Wait()

	e := logger.only(t, "Secret connection field has a value in jsonData.config, which is ignored; enter it in the connection's settings")
	if e.level != "warn" || e.fields["field"] != "tenant" || e.fields["datasourceUid"] != "ds1" || e.fields["manifest"] != "secrets" {
		t.Fatalf("unexpected log line: %+v", e)
	}
	if strings.Contains(fmt.Sprint(logger.entries), readableSecret) {
		t.Fatalf("the value was logged: %+v", logger.entries)
	}
}

func TestSaveAndTestWarnsAboutIgnoredSecrets(t *testing.T) {
	cases := []struct {
		name   string
		config map[string]any
		warns  bool
	}{
		{"readable copy of a secret", map[string]any{"tenant": readableSecret}, true},
		{"no readable copy", map[string]any{"region": "us"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ds := newDS(t, "https://api.example.com", map[string]any{"config": c.config}, nil)
			ds.source = staticSource{mustManifest(t, secretFieldsManifest)}
			res, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
			if err != nil || res.Status != backend.HealthStatusOk {
				t.Fatalf("health = %+v, %v; want ok", res, err)
			}
			warned := strings.Contains(res.Message, ignoredSecretsWarning([]string{"tenant"}))
			if warned != c.warns {
				t.Fatalf("message %q: warned = %v, want %v", res.Message, warned, c.warns)
			}
			if strings.Contains(res.Message, readableSecret) {
				t.Fatalf("the message quotes the value: %q", res.Message)
			}
		})
	}
}

func TestWarnIgnoredSecretsLeavesFailuresAlone(t *testing.T) {
	res := &backend.CheckHealthResult{Status: backend.HealthStatusError, Message: "boom"}
	warnIgnoredSecrets(res, []string{"tenant"})
	if res.Message != "boom" {
		t.Fatalf("message = %q, want the failure unchanged", res.Message)
	}
	warnIgnoredSecrets(nil, []string{"tenant"})
}
