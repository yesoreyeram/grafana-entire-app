package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

func TestSecretMatcherMask(t *testing.T) {
	const slash, special = "abc/def", `a/b "c`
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
		{"encoded forms", []string{special}, url.QueryEscape(special) + "|" + url.PathEscape(special) + "|" + manifest.EscapeJSONString(special), "***|***|***"},
		{"part of the longer secret alone", []string{"shared", "shared-token"}, "shared-tok", "***-tok"},

		{"lower case escape", []string{slash}, "k=abc%2fdef&x", "k=***&x"},
		{"escaped letters", []string{slash}, "k=ab%63%2Fdef", "k=***"},
		{"every byte escaped", []string{slash}, "%61%62%63%2f%64%65%66", "***"},
		{"escape left out", []string{"a/b&c"}, "k=a%2Fb&c", "k=***"},
		{"space as plus and escaped", []string{"two big words"}, "k=two+big%20words", "k=***"},
		{"multi-byte character", []string{"clé-9"}, "k=cl%c3%A9-9", "k=***"},
		{"half of a multi-byte character", []string{"clé-9"}, "k=cl%c3\xa9-9", "k=***"},
		{"URL inside a URL", []string{slash}, "next=k%3Dabc%252Fdef", "next=k%3D***"},
		{"three levels", []string{slash}, "abc%25252fdef", "***"},
		{"plus encoded again", []string{"two words"}, "two%2Bwords", "***"},
		{"JSON escaped slash", []string{slash}, `{"k":"abc\/def"}`, `{"k":"***"}`},
		{"escaped in JSON and partly in a URL", []string{`a/b&c"d`}, `{"k":"a%2Fb\u0026c%22d"}`, `{"k":"***"}`},
		{"JSON in a URL", []string{`a"bc`}, `a%5C%22bc`, "***"},

		{"secret with an escape of its own", []string{"a%2Fb"}, "a%2Fb a%252Fb a%252fb", "*** *** a%252fb"},
		{"percent read both ways", []string{"100%25"}, "100%25 100%2525", "*** ***"},
		{"longest reading wins", []string{"100%"}, "100%25!", "***!"},
		{"invalid UTF-8 secret", []string{"k\xffy"}, "k%FFy k\xffy", "*** ***"},
		{"another escape", []string{slash}, "abc%2Edef", "abc%2Edef"},
		{"broken escape", []string{slash}, "abc%2", "abc%2"},
		{"escape that is not hex", []string{slash}, "abc%zzdef", "abc%zzdef"},
		{"plus is only a space", []string{"a+b+c"}, "a b c", "a b c"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newSecretMatcher(tt.secrets)
			if got := m.mask(tt.text); got != tt.want {
				t.Fatalf("mask(%q) = %q, want %q", tt.text, got, tt.want)
			}
			if got, want := m.contains(tt.text), tt.text != tt.want; got != want {
				t.Fatalf("contains(%q) = %v, want %v", tt.text, got, want)
			}
		})
	}
}

// spellingsRegexp is a second, slower implementation of secretPattern: an
// expression for every spelling of a secret, anchored at the start.
func spellingsRegexp(secret string) *regexp.Regexp {
	encodable := func(text string) string {
		var b strings.Builder
		for i := range len(text) {
			c := text[i]
			hex := fmt.Sprintf("%02x", c)
			literal := ""
			if c < utf8.RuneSelf {
				literal = regexp.QuoteMeta(string(c)) + "|"
			}
			if c == ' ' {
				literal += `\+|`
				hex = "20|2b"
			}
			fmt.Fprintf(&b, "(?:%s%%(?:25){0,2}(?i:%s))", literal, hex)
		}
		return b.String()
	}
	var expr strings.Builder
	for _, char := range secret {
		text := string(char)
		alternatives := []string{encodable(text), regexp.QuoteMeta(text)}
		if escaped := manifest.EscapeJSONString(text); escaped != text {
			alternatives = append(alternatives, encodable(escaped))
		}
		if char == '/' {
			alternatives = append(alternatives, encodable(`\/`))
		}
		expr.WriteString("(?:" + strings.Join(alternatives, "|") + ")")
	}
	re := regexp.MustCompile("^(?:" + expr.String() + ")")
	re.Longest()
	return re
}

// FuzzSecretMatcher checks that every byte of every spelling of two secrets,
// which may overlap, is masked and that the text around them is kept.
func FuzzSecretMatcher(f *testing.F) {
	f.Add("key shared-prefix-token.", "shared-prefix", "shared-prefix-token")
	f.Add("abc-def-ghi", "abc-def", "def-ghi")
	f.Add("ababab", "abab", "bab")
	f.Add("k=ab%63%2fdef&n=abc%252Fdef", "abc/def", "%2f")
	f.Add("100%2525 a+b%20c%2B", "100%25", "a b c ")
	f.Add(`{"u":"a%2Fb\u0026c","v":"a\/b"}`, "a/b&c", "a/b")
	f.Fuzz(func(t *testing.T, text, a, b string) {
		if len(text) > 256 || len(a)+len(b) > 64 || strings.Contains(text, "*") ||
			!utf8.ValidString(text) || !utf8.ValidString(a) || !utf8.ValidString(b) {
			t.Skip()
		}
		secret := make([]bool, len(text))
		for _, s := range []string{a, b} {
			if s == "" {
				continue
			}
			re := spellingsRegexp(s)
			for i := range text {
				if loc := re.FindStringIndex(text[i:]); loc != nil {
					for j := i; j < i+loc[1]; j++ {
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
		m := newSecretMatcher([]string{a, b})
		got := m.mask(text)
		if rest := strings.ReplaceAll(got, masked, ""); rest != kept.String() {
			t.Fatalf("mask(%q) with %q, %q = %q: keeps %q, want %q", text, a, b, got, rest, kept.String())
		}
		if m.contains(text) != (got != text) {
			t.Fatalf("contains(%q) with %q, %q = %v, but mask returns %q", text, a, b, m.contains(text), got)
		}
	})
}

// BenchmarkSecretMatcher measures a large body: as plain text, with escapes
// that spell no secret, and with escapes that almost do.
func BenchmarkSecretMatcher(b *testing.B) {
	m := newSecretMatcher([]string{"abc/def-0123456789", "another%secret", "bearer token value"})
	for name, part := range map[string]string{
		"plain": "a row of ordinary text, ", "escapes": "a%20row%20of+text%2C ", "near misses": "abc%2Fdef-012345678x%25%25",
	} {
		b.Run(name, func(b *testing.B) {
			text := strings.Repeat(part, (1<<20)/len(part))
			b.SetBytes(int64(len(text)))
			for b.Loop() {
				m.mask(text)
			}
		})
	}
}

// An upstream, or a proxy in front of it, can echo a secret in an encoding the
// plugin never wrote (AUTH-SEC-03).
func TestEchoedSecretIsHiddenInEverySpelling(t *testing.T) {
	const token = "abc/def&ghi"
	for name, echoed := range map[string]string{
		"lower case":       "abc%2fdef%26ghi",
		"partly encoded":   "ab%63%2Fdef&ghi",
		"URL inside a URL": "abc%252Fdef%2526ghi",
	} {
		t.Run(name, func(t *testing.T) {
			status := http.StatusOK
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
				_ = json.NewEncoder(w).Encode([]any{map[string]any{"at": "/cb/" + echoed, "nested": map[string]any{"at": echoed}}})
			}))
			defer srv.Close()
			ds := newDS(t, srv.URL, map[string]any{"authType": "bearer"}, map[string]string{"token": token})
			ds.source = staticSource{mustManifest(t, echoManifest)}

			res := run(t, ds, `{"queryId":"echo"}`)
			if res.Error != nil || len(res.Frames) != 1 {
				t.Fatalf("unexpected response: %+v", res)
			}
			if values := frameStrings(t, res.Frames[0]); strings.Contains(values, "ghi") || strings.Count(values, masked) != 2 {
				t.Errorf("frame values = %s, want both echoes masked", values)
			}

			status = http.StatusUnauthorized
			if detail := inspectedError(t, ds, `{"queryId":"echo"}`); strings.Contains(detail, "ghi") || !strings.Contains(detail, masked) {
				t.Errorf("detail = %q, want the echo masked", detail)
			}
		})
	}
}

// A 16 KiB secret with every byte percent-encoded that is cut where the
// reading stops leaves nothing of itself in a quote (AUTH-SEC-03).
func TestRedactPrefixHidesAnEncodedSecretCutAtTheEnd(t *testing.T) {
	secret := strings.Repeat("Z", 16<<10)
	encoded := strings.Repeat("%5a", len(secret))
	const limit = 1 << 20
	body := strings.Repeat("-", limit-len(encoded)+1) + encoded
	got, more := redactPrefix([]byte(body), limit, newSecretMatcher([]string{secret}).mask)
	if !more || strings.Contains(got, "%5") {
		t.Fatalf("more = %v, text ends with %q; want no part of the secret", more, got[len(got)-20:])
	}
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
	basic := models.BasicCredential(user, password)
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
