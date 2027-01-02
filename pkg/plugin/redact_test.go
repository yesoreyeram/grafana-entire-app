package plugin

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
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
	basic := models.BasicCredential(user, password)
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
	basic := models.BasicCredential("reader", "long-password")
	if msg := res.Error.Error(); strings.Contains(msg, basic) {
		t.Fatalf("error = %q, leaks the Basic credential", msg)
	}
	if detail := inspectedError(t, ds, `{"queryId":"q"}`); strings.Contains(detail, basic) || !strings.Contains(detail, "Basic ***") {
		t.Fatalf("detail = %q, want the echoed Basic credential redacted", detail)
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
	ds.settings.SetSecrets(map[string]string{"config.tenant": twoByteSecret})
	ds.logConfigured(context.Background())
	e := logger.only(t, "Connection has a secret shorter than 3 characters; error details are withheld")
	if e.level != "warn" || e.fields["datasourceUid"] != "conn-uid" {
		t.Errorf("unexpected line %+v", e)
	}
}

func TestRedactThenCut(t *testing.T) {
	const secret = "k3y-0123456789abcdef0123456789ab"
	big := strings.Repeat("x", secretMarginBytes)
	tests := []struct {
		name     string
		body     string
		more     bool
		max      int
		want     string
		wantCut  bool
		wantNone string
	}{
		{name: "short body", body: "ok", max: 10, want: "ok"},
		{name: "exactly the limit", body: "abcde", max: 5, want: "abcde"},
		{name: "cut on a rune boundary", body: "ééé", max: 2, want: "éé", wantCut: true},
		{name: "invalid UTF-8 dropped", body: "a\xffb", max: 5, want: "ab"},
		{name: "secret straddling the cut", body: "ab" + secret, max: 4, want: "ab**", wantCut: true, wantNone: "k3y"},
		{name: "secret redacted whole", body: "ab" + secret + "cd", max: 10, want: "ab***cd"},
		{name: "body past the window", body: "ab" + big + big, max: 4, want: "abxx", wantCut: true},
		{name: "start of a longer body keeps a margin", body: "ab" + big + secret[:10], more: true, max: 4, want: "abxx", wantCut: true},
		{
			name: "start of a longer body too short to quote safely", body: "ab" + secret[:10], more: true, max: 4,
			want: "", wantCut: true, wantNone: "k3y",
		},
		{
			// Many echoed secrets shrink the window's text below the limit,
			// so the window grows past the secret cut at its first end.
			name: "secrets that shrink the window", body: strings.Repeat(secret, 2*secretMarginBytes/len(secret)) + "tail", max: 200,
			want: strings.Repeat(masked, 2*secretMarginBytes/len(secret))[:200], wantCut: true, wantNone: "k3y",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, cut := redactThenCut([]byte(tt.body), tt.more, tt.max, redactWords(secret))
			if got != tt.want || cut != tt.wantCut {
				t.Fatalf("redactThenCut() = %.60q, %v; want %.60q, %v", got, cut, tt.want, tt.wantCut)
			}
			if tt.wantNone != "" && strings.Contains(got, tt.wantNone) {
				t.Fatalf("quote leaks the start of the secret: %q", got)
			}
		})
	}
}

// TestRedactThenCutLeavesNoPrefixAnywhere puts a secret at every offset
// around the cut and checks that no part of it of 3 bytes or more survives.
func TestRedactThenCutLeavesNoPrefixAnywhere(t *testing.T) {
	const secret, limit = "ZQXJ0123456789abcdefghijklmnopqr", 200
	for offset := limit - len(secret) - 2; offset <= limit+2; offset++ {
		body := strings.Repeat("-", offset) + secret + strings.Repeat("-", 300)
		got, _ := redactThenCut([]byte(body), false, limit, redactWords(secret))
		if strings.Contains(got, secret[:3]) {
			t.Fatalf("offset %d: quote keeps the start of the secret: %q", offset, got)
		}
	}
}

// FuzzRedactThenCut checks that a quote is valid UTF-8, within the limit and
// never contains the secret, wherever it sits.
func FuzzRedactThenCut(f *testing.F) {
	f.Add([]byte(strings.Repeat("é", maxErrorBodyChars-3)+"key-123"), "key-123", false)
	f.Add([]byte("a\xffb\xfekey"), "key", true)
	f.Fuzz(func(t *testing.T, body []byte, secret string, more bool) {
		if len(secret) < minRedactableLen || len(secret) > 1<<10 || strings.Contains(secret, "*") || !utf8.ValidString(secret) {
			t.Skip()
		}
		got, _ := redactThenCut(body, more, maxErrorBodyChars, redactWords(secret))
		if !utf8.ValidString(got) {
			t.Fatalf("quote is not valid UTF-8: %q", got)
		}
		if n := utf8.RuneCountInString(got); n > maxErrorBodyChars {
			t.Fatalf("quote has %d runes, limit %d", n, maxErrorBodyChars)
		}
		if strings.Contains(got, secret) {
			t.Fatalf("quote contains the secret %q: %q", secret, got)
		}
	})
}

// TestErrorsHideASecretThatCrossesTheSnippetCut is the regression test for
// #76: an upstream error body that echoes a secret across the 200-character
// cut must not leave any prefix of it in query or Save & test errors.
func TestErrorsHideASecretThatCrossesTheSnippetCut(t *testing.T) {
	const (
		key      = "AKZQ0123456789abcdefghijklmnopqr" // 32 characters
		field    = "FLDZ0123456789abcdefghijklmnopqr"
		user     = "reader"
		password = "PWDZ-long-password"
	)
	basic := models.BasicCredential(user, password)
	tests := []struct {
		name     string
		jsonData map[string]any
		secure   map[string]string
		echoed   string
	}{
		{"api key", map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": key}, key},
		{"secret connection field", map[string]any{"authType": "none"}, map[string]string{"config.tenant": field}, field},
		{"basic credential", map[string]any{"authType": "basic", "username": user}, map[string]string{"password": password}, basic},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := strings.Repeat("e", 190) + tt.echoed + " rejected"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(body))
			}))
			t.Cleanup(srv.Close)
			ds := newDS(t, srv.URL, tt.jsonData, tt.secure)
			ds.source = staticSource{mustManifest(t, `{"name":"demo","auth":{"types":["none","apiKey","basic"]},
				"connection":{"fields":[{"key":"tenant","type":"secret"}]},
				"health":{"path":"/"},"queries":[{"id":"q","request":{"path":"/"}}]}`)}

			res := run(t, ds, `{"queryId":"q"}`)
			if res.Error == nil {
				t.Fatal("want an upstream error")
			}
			health, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
			if err != nil {
				t.Fatal(err)
			}
			detail := inspectedError(t, ds, `{"queryId":"q"}`)
			if !strings.Contains(detail, strings.Repeat("e", 190)+"**") {
				t.Errorf("detail = %q, want the quote cut inside the mask", detail)
			}
			for where, msg := range map[string]string{"query": res.Error.Error(), "health": health.Message, "detail": detail} {
				if strings.Contains(msg, tt.echoed[:3]) {
					t.Errorf("%s error = %q, leaks the start of the secret", where, msg)
				}
			}
		})
	}
}
