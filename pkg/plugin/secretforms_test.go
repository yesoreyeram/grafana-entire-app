package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

func TestMaskForms(t *testing.T) {
	tests := []struct {
		name    string
		secrets []string
		text    string
		want    string
	}{
		{"no secrets", nil, "text", "text"},
		{"empty secret", []string{""}, "text", "text"},
		{"no match", []string{"secret"}, "text", "text"},
		{"prefix of a longer secret", []string{"shared", "shared-token"}, "key shared-token!", "key ***!"},
		{"longer secret listed first", []string{"shared-token", "shared"}, "key shared-token!", "key ***!"},
		{"middle of a longer secret", []string{"red-to", "shared-token"}, "shared-token", "***"},
		{"secrets that overlap in the text", []string{"abc-def", "def-ghi"}, "x abc-def-ghi y", "x *** y"},
		{"secret that overlaps itself", []string{"abab"}, "xababab!", "x***!"},
		{"adjacent secrets stay separate", []string{"abc"}, "abcabc", "******"},
		{"encoded forms", []string{`a/b "c`}, url.QueryEscape(`a/b "c`) + "|" + url.PathEscape(`a/b "c`) + "|" + manifest.EscapeJSONString(`a/b "c`), "***|***|***"},
		{"part of the longer secret alone", []string{"shared", "shared-token"}, "shared-tok", "***-tok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := maskForms(tt.text, secretForms(tt.secrets)); got != tt.want {
				t.Fatalf("maskForms(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}

// FuzzMaskForms checks that every byte of every occurrence of two secrets,
// which may overlap, is masked and that the text around them is kept.
func FuzzMaskForms(f *testing.F) {
	f.Add("key shared-prefix-token.", "shared-prefix", "shared-prefix-token")
	f.Add("abc-def-ghi", "abc-def", "def-ghi")
	f.Add("ababab", "abab", "bab")
	f.Fuzz(func(t *testing.T, text, a, b string) {
		if len(text) > 1<<10 || strings.Contains(text, "*") {
			t.Skip()
		}
		forms := secretForms([]string{a, b})
		secret := make([]bool, len(text))
		for _, form := range forms {
			for i := 0; i+len(form) <= len(text); i++ {
				if text[i:i+len(form)] == form {
					for j := i; j < i+len(form); j++ {
						secret[j] = true
					}
				}
			}
		}
		var kept strings.Builder
		for i := range secret {
			if !secret[i] {
				kept.WriteByte(text[i])
			}
		}
		got := maskForms(text, forms)
		if rest := strings.ReplaceAll(got, masked, ""); rest != kept.String() {
			t.Fatalf("maskForms(%q) with %q, %q = %q: keeps %q, want %q", text, a, b, got, rest, kept.String())
		}
	})
}

// A saved secret stays a redaction target after the auth type changes, so two
// secrets where one starts the other are both live (AUTH-NFR-09).
func TestQueryErrorHidesOverlappingSecrets(t *testing.T) {
	const apiKey, token = "shared-prefix", "shared-prefix-private-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("bad credential " + r.Header.Get("Authorization")))
	}))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{"authType": "bearer"}, map[string]string{"apiKey": apiKey, "token": token})
	ds.source = staticSource{mustManifest(t, echoManifest)}

	res := run(t, ds, `{"queryId":"echo"}`)
	if res.Error == nil || strings.Contains(res.Error.Error(), "private-token") {
		t.Fatalf("error = %v, want one without the token", res.Error)
	}
	detail := inspectedError(t, ds, `{"queryId":"echo"}`)
	if !strings.Contains(detail, "bad credential Bearer "+masked) || strings.Contains(detail, "private-token") {
		t.Fatalf("detail = %q, want the upstream error with the token masked", detail)
	}
}

// A numeric column named after an echoed secret gets a precision notice that
// names the column (AUTH-NFR-09).
func TestQueryNoticesHideEchoedSecrets(t *testing.T) {
	const token = "private-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"` + token + `":1},{"` + token + `":9007199254740993}]`))
	}))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{"authType": "bearer"}, map[string]string{"token": token})
	ds.source = staticSource{mustManifest(t, echoManifest)}

	res := run(t, ds, `{"queryId":"echo"}`)
	if res.Error != nil || len(res.Frames) != 1 {
		t.Fatalf("unexpected response: %+v", res)
	}
	notices := res.Frames[0].Meta.Notices
	if len(notices) != 1 || !strings.Contains(notices[0].Text, `field "***"`) {
		t.Fatalf("notices = %+v, want the precision notice with the field name masked", notices)
	}
	frame, err := json.Marshal(res.Frames[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(frame), token) {
		t.Fatalf("frame leaks the token: %s", frame)
	}
}

func TestFrameRedactorNoticeWithAShortSecret(t *testing.T) {
	frame := data.NewFrame("q").SetMeta(&data.FrameMeta{Notices: []data.Notice{
		{Severity: data.NoticeSeverityInfo, Text: `field "Zq" is rounded`},
		{Severity: data.NoticeSeverityWarning, Text: "100 rows"},
	}})
	newFrameRedactor([]string{"Zq"}).apply(frame)
	got := frame.Meta.Notices
	if len(got) != 2 || got[0].Text != withheldMessage || got[0].Severity != data.NoticeSeverityInfo || got[1].Text != "100 rows" {
		t.Fatalf("notices = %+v, want only the first one's text withheld", got)
	}
}

// An upstream that puts the connection's Basic credential into a Location for
// another host must not get it followed there, padded or not, also when the
// redirected request didn't carry it (AUTH-NFR-09).
func TestRedirectCarryingBasicCredentialIsRefused(t *testing.T) {
	const user, password = "bob", "pw-secret1"
	basic := basicCredential(user, password)
	if !strings.HasSuffix(basic, "=") {
		t.Fatalf("credential %q has no padding: the unpadded case tests nothing", basic)
	}
	for name, echoed := range map[string]string{
		"padded":          basic,
		"without padding": strings.TrimRight(basic, "="),
		"query-escaped":   url.QueryEscape(basic),
	} {
		t.Run(name, func(t *testing.T) {
			other := newRecorder(t)
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, other.srv.URL+"/login?next="+echoed, http.StatusFound)
			}))
			defer origin.Close()
			ds := newDS(t, origin.URL, map[string]any{"authType": "none", "username": user}, map[string]string{"password": password})
			ds.source = staticSource{mustManifest(t, echoManifest)}

			res := run(t, ds, `{"queryId":"echo"}`)
			if res.Error == nil || res.Error.Error() != redirectRefusal {
				t.Fatalf("error = %v, want the redirect refused", res.Error)
			}
			if detail := inspectedError(t, ds, `{"queryId":"echo"}`); detail != errSecretInRedirect.Error() {
				t.Fatalf("detail = %q, want the cause without the URL", detail)
			}
			if strings.Contains(res.Error.Error(), strings.TrimRight(basic, "=")) {
				t.Fatalf("error leaks the credential: %v", res.Error)
			}
			if other.hits.Load() != 0 {
				t.Fatal("the other host received the credential")
			}
		})
	}
}

// A field that stops being secret keeps its saved secret, which the type
// check must refuse without quoting any of it, on every path (AUTH-NFR-09).
func TestFieldThatWasSecretNeverReachesAnError(t *testing.T) {
	// Longer than the 64 characters a refused value is shortened to.
	secret := "ZQXJ" + strings.Repeat("0123456789", 8)
	fields := map[string]string{
		"number": `{"key":"tenant","label":"Tenant","type":"number"}`,
		"select": `{"key":"tenant","label":"Tenant","type":"select","options":["a","b"]}`,
	}
	kinds := map[string]string{
		"http": `{"name":"demo","connection":{"fields":[FIELD]},"health":{"path":"/"},
			"queries":[{"id":"q","request":{"path":"/${config.tenant}"}}]}`,
		"sql": `{"schemaVersion":1,"kind":"sql","driver":"postgres","name":"demo","connection":{"fields":[FIELD]},
			"queries":[{"id":"q","sql":"SELECT ${config.tenant}"}]}`,
	}
	for kind, template := range kinds {
		for typ, field := range fields {
			t.Run(kind+"/"+typ, func(t *testing.T) {
				ds := newDS(t, "https://api.example.com", map[string]any{"host": "db.example.com", "database": "shop", "username": "reader"},
					map[string]string{"config.tenant": secret})
				ds.source = staticSource{mustManifest(t, strings.Replace(template, "FIELD", field, 1))}

				res := run(t, ds, `{"queryId":"q"}`)
				if res.Error == nil {
					t.Fatal("want the field refused")
				}
				health, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
				if err != nil {
					t.Fatal(err)
				}
				for where, msg := range map[string]string{"query": res.Error.Error(), "health": health.Message} {
					if !strings.Contains(msg, `connection field "Tenant" still has a value saved as a secret`) {
						t.Errorf("%s error = %q, want it to name the field and the cause", where, msg)
					}
					if strings.Contains(msg, secret[:4]) {
						t.Errorf("%s error = %q, leaks the start of the secret", where, msg)
					}
				}
			})
		}
	}
}
