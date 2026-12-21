package plugin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// echoManifest calls an upstream that echoes the request back, like
// httpbin's /anything, with every auth type and a secret connection field.
const echoManifest = `{
  "name": "demo",
  "auth": { "types": ["basic", "bearer", "apiKey"], "apiKey": { "in": "header", "name": "X-Api-Key" } },
  "connection": { "fields": [ { "key": "tenant", "type": "secret" } ] },
  "queries": [ { "id": "echo", "request": { "path": "/anything", "query": { "tenant": "${config.tenant}" } } } ]
}`

// echoServer answers with the request's headers and URL as JSON.
func echoServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"headers": r.Header, "url": r.URL.String()})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestQueryFramesHideEchoedSecrets(t *testing.T) {
	const (
		password = "long-password"
		token    = "tok-123456"
		apiKey   = "k&y=1 2"
		tenant   = "tenant/secret"
	)
	tests := []struct {
		name     string
		jsonData map[string]any
		secure   map[string]string
		leaked   []string
	}{
		{"basic", map[string]any{"authType": "basic", "username": "reader"}, map[string]string{"password": password},
			[]string{password, basicCredential("reader", password)}},
		{"bearer token", map[string]any{"authType": "bearer"}, map[string]string{"token": token}, []string{token}},
		{"api key", map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": apiKey},
			[]string{apiKey, manifest.EscapeJSONString(apiKey)}},
		{"secret connection field", map[string]any{}, map[string]string{"config.tenant": tenant},
			[]string{tenant, url.QueryEscape(tenant)}},
	}
	srv := echoServer(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ds := newDS(t, srv.URL, tt.jsonData, tt.secure)
			ds.source = staticSource{mustManifest(t, echoManifest)}

			res := run(t, ds, `{"queryId":"echo"}`)
			if res.Error != nil || len(res.Frames) != 1 {
				t.Fatalf("unexpected response: %+v", res)
			}
			values := frameStrings(t, res.Frames[0])
			if !strings.Contains(values, masked) {
				t.Fatalf("frame values %q: want the echoed secret replaced by %s", values, masked)
			}
			for _, secret := range tt.leaked {
				if strings.Contains(values, secret) {
					t.Errorf("frame values %q contain the secret %q", values, secret)
				}
			}
		})
	}
}

func TestQueryFramesKeepDataWithoutSecrets(t *testing.T) {
	srv := echoServer(t)
	ds := newDS(t, srv.URL, map[string]any{}, nil)
	ds.source = staticSource{mustManifest(t, echoManifest)}

	res := run(t, ds, `{"queryId":"echo"}`)
	if res.Error != nil {
		t.Fatal(res.Error)
	}
	if values := frameStrings(t, res.Frames[0]); strings.Contains(values, masked) || !strings.Contains(values, "/anything") {
		t.Fatalf("frame values %q: want them unchanged", values)
	}
}

func TestFrameRedactor(t *testing.T) {
	const secret = `s3c"ret/1`
	long := frameRedactor{redactable: []string{secret}}
	short := frameRedactor{short: []string{"Zq"}}
	str := func(s string) *string { return &s }
	raw := func(s string) *json.RawMessage { j := json.RawMessage(s); return &j }

	tests := []struct {
		name     string
		r        frameRedactor
		field    *data.Field
		want     any
		wantName string
		notice   bool
	}{
		{"string", long, data.NewField("v", nil, []string{"key " + secret}), "key ***", "v", false},
		{"nullable string", long, data.NewField("v", nil, []*string{str("q=" + url.QueryEscape(secret))}), str("q=***"), "v", false},
		{"nil string stays nil", long, data.NewField("v", nil, []*string{nil}), (*string)(nil), "v", false},
		{"path-escaped", long, data.NewField("v", nil, []string{"/t/" + url.PathEscape(secret)}), "/t/***", "v", false},
		{"json string token", long, data.NewField("v", nil, []json.RawMessage{json.RawMessage(`{"k":"` + manifest.EscapeJSONString(secret) + `"}`)}),
			json.RawMessage(`{"k":"***"}`), "v", false},
		{"nullable json", long, data.NewField("v", nil, []*json.RawMessage{raw(`["` + manifest.EscapeJSONString(secret) + `"]`)}), raw(`["***"]`), "v", false},
		{"field name", long, data.NewField("x-"+secret, nil, []string{"a"}), "a", "x-***", false},
		{"short secret withholds the value", short, data.NewField("v", nil, []string{"echo Zq here"}), masked, "v", true},
		{"short secret in json", short, data.NewField("v", nil, []json.RawMessage{json.RawMessage(`{"k":"Zq"}`)}), maskedJSON, "v", true},
		{"value without a short secret is kept", short, data.NewField("v", nil, []string{"plain"}), "plain", "v", false},
		{"numbers are not touched", long, data.NewField("v", nil, []float64{1}), 1.0, "v", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frame := data.NewFrame("q", tt.field)
			tt.r.apply(frame)
			if got := frame.Fields[0].At(0); !equalJSON(t, got, tt.want) {
				t.Errorf("value = %#v, want %#v", got, tt.want)
			}
			if frame.Fields[0].Name != tt.wantName {
				t.Errorf("name = %q, want %q", frame.Fields[0].Name, tt.wantName)
			}
			if hasNotice := frame.Meta != nil && len(frame.Meta.Notices) > 0; hasNotice != tt.notice {
				t.Errorf("notice = %v, want %v", hasNotice, tt.notice)
			}
		})
	}
}

func TestFrameRedactorLabels(t *testing.T) {
	r := frameRedactor{redactable: []string{"secret-host"}, short: []string{"Zq"}}
	f := data.NewField("value", data.Labels{"host": "db.secret-host.local", "Zq": "x"}, []float64{1})
	frame := data.NewFrame("q", f)
	r.apply(frame)
	want := data.Labels{"host": "db.***.local", masked: "x"}
	if f.Labels.String() != want.String() {
		t.Fatalf("labels = %v, want %v", f.Labels, want)
	}
	if frame.Meta == nil || len(frame.Meta.Notices) != 1 || frame.Meta.Notices[0].Text != withheldValueNotice {
		t.Fatalf("want one withheld notice, got %+v", frame.Meta)
	}
}

func TestFrameRedactorReplacesJSONItCantKeepValid(t *testing.T) {
	r := frameRedactor{redactable: []string{"12345"}}
	frame := data.NewFrame("q", data.NewField("v", nil, []json.RawMessage{json.RawMessage(`{"n":123456}`)}))
	r.apply(frame)
	if got := frame.Fields[0].At(0).(json.RawMessage); string(got) != string(maskedJSON) {
		t.Fatalf("value = %s, want %s: a secret cut out of a number leaves invalid JSON", got, maskedJSON)
	}
}

func TestFrameRedactorWithoutSecretsLeavesFrameAlone(t *testing.T) {
	ds := newDS(t, "", map[string]any{}, map[string]string{"config.tenant": ""})
	frame := data.NewFrame("q", data.NewField("v", nil, []string{"***-free data"}))
	ds.frameRedactor().apply(frame)
	ds.frameRedactor().apply(nil)
	if got := frame.Fields[0].At(0); got != "***-free data" || frame.Meta != nil {
		t.Fatalf("frame changed: %v %+v", got, frame.Meta)
	}
}

// frameStrings joins every string value and field name of frame.
func frameStrings(t *testing.T, frame *data.Frame) string {
	t.Helper()
	var b strings.Builder
	for _, f := range frame.Fields {
		b.WriteString(f.Name + "\n")
		for i := 0; i < f.Len(); i++ {
			switch v := f.At(i).(type) {
			case string:
				b.WriteString(v + "\n")
			case *string:
				if v != nil {
					b.WriteString(*v + "\n")
				}
			}
		}
	}
	return b.String()
}

// equalJSON compares two field values by their JSON form, so pointers
// compare by what they point to.
func equalJSON(t *testing.T, a, b any) bool {
	t.Helper()
	ja, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	jb, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(ja) == string(jb)
}

// FuzzFrameRedactorJSON checks that a JSON value stays valid JSON whatever
// secret is cut out of it, so panels can always parse redacted values.
func FuzzFrameRedactorJSON(f *testing.F) {
	f.Add(`{"k":"s3cret"}`, "s3cret")
	f.Add(`{"n":123456}`, "234")
	f.Add(`["a\"b","c"]`, `a"b`)
	f.Add(`{"s3cret":true}`, "s3cret")
	f.Add(`"Zq"`, "Zq")
	f.Fuzz(func(t *testing.T, value, secret string) {
		if !json.Valid([]byte(value)) || secret == "" {
			return
		}
		r := frameRedactor{}
		if len(secret) < minRedactableLen {
			r.short = []string{secret}
		} else {
			r.redactable = []string{secret}
		}
		got, _ := r.json(json.RawMessage(value))
		if !json.Valid(got) {
			t.Fatalf("json(%q) with secret %q = %q, not valid JSON", value, secret, got)
		}
	})
}
