package plugin

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

const (
	formType = "application/x-www-form-urlencoded"
	jsonType = "application/json"
)

// nestJSON puts value inside depth arrays.
func nestJSON(value string, depth int) string {
	return strings.Repeat("[", depth) + value + strings.Repeat("]", depth)
}

// asJSONString encodes a document as a JSON string, times over.
func asJSONString(s string, times int) string {
	for range times {
		raw, _ := json.Marshal(s) // a string always marshals
		s = string(raw)
	}
	return s
}

// SEC-INSP-05: the token abc123 was issued by the upstream, so only the shape
// around it says that it is one; s3cret is the connection's own.
func TestPreviewBodyMasksCredentials(t *testing.T) {
	tests := []struct {
		name, contentType, body, want string
	}{
		// Names
		{"nested key", jsonType, `{"a":{"refreshToken":"abc123"},"b":1}`, `{"a":{"refresh_token":"***"},"b":1}`},
		{"separators and case", jsonType, `{"API.key":"abc123","private key":"abc123","X-Api-Key":"abc123"}`, `{"api_key":"***","private_key":"***","***":"***"}`},
		{"escaped key", jsonType, `{"\u0074oken":"abc123"}`, `{"token":"***"}`},
		{"duplicate keys", jsonType, `{"token":"abc123","token":"abc123"}`, `{"token":"***","token":"***"}`},
		{"URL as a key", jsonType, `{"/d?sig=abc123":1}`, `{"/d?sig=***":1}`},
		{"token in a key", jsonType, `{"access_token_abc123":"x"}`, `{"***":"***"}`},
		{"punctuation in a key", jsonType, `{"access_token_---":"abc123"}`, `{"access_token":"***"}`},
		{"SAML", jsonType, `{"SAMLResponse":"abc123"}`, `{"***":"***"}`},
		{"similar names stay", jsonType, `{"author":"a","passenger":"b","compass":"c","token_type":"Bearer","session_count":3}`, `{"author":"a","passenger":"b","compass":"c","token_type":"Bearer","session_count":3}`},
		// Values
		{"numbers", jsonType, `{"otp":123456,"token":123456}`, `{"otp":"***","token":"***"}`},
		{"booleans and null stay", jsonType, `{"token":null,"password":true}`, `{"token":null,"password":true}`},
		{"counters stay", jsonType, `{"max_tokens":4096,"total_tokens":7,"expires_in":3600}`, `{"max_tokens":4096,"total_tokens":7,"expires_in":3600}`},
		{"text in a counter", jsonType, `{"max_tokens":"abc123"}`, `{"max_tokens":"***"}`},
		{"token in a counter's name", jsonType, `{"abc123_tokens":5}`, `{"***":5}`},
		{"containers go whole", jsonType, `{"tokens":{"abc123":{"expires_in":3600}},"credential":{"count":123456},"session":["abc123"]}`, `{"tokens":"***","credential":"***","session":"***"}`},
		// Siblings
		{"OAuth code", jsonType, `{"code":"abc123","state":"s"}`, `{"code":"***","state":"s"}`},
		{"other code", jsonType, `{"code":"not_found"}`, `{"code":"not_found"}`},
		{"name and value", jsonType, `{"name":"Authorization","value":"Bearer abc123"}`, `{"name":"Authorization","value":"***"}`},
		{"value before key", jsonType, `{"value":"Bearer abc123","key":"authorization"}`, `{"value":"***","key":"Authorization"}`},
		{"numeric pair", jsonType, `{"name":"otp","value":123456}`, `{"name":"otp","value":"***"}`},
		{"container in a pair", jsonType, `{"name":"otp","data":{"count":123456}}`, `{"name":"otp","data":"***"}`},
		{"token in a label", jsonType, `{"name":"access_token_abc123","value":"abc123"}`, `{"name":"***","value":"***"}`},
		{"neutral pair", jsonType, `{"name":"region","value":"eu"}`, `{"name":"region","value":"eu"}`},
		// Strings in strings
		{"JSON in a string", jsonType, `{"error":"{\"access_token\":\"abc123\"}"}`, `{"error":"{\"access_token\":\"***\"}"}`},
		{"JSON encoded three times", jsonType, `{"error":` + asJSONString(`{"access_token":"abc123"}`, 3) + `}`, `{"error":` + asJSONString(`{"access_token":"***"}`, 3) + `}`},
		{"stream in a string", jsonType, `["null {\"token\":\"abc123\"}"]`, `["null\n{\"token\":\"***\"}"]`},
		{"cut JSON in a string", jsonType, `{"error":"{\"x\":\"abc123"}`, `{"error":"***"}`},
		{"JSON too deep in a string", jsonType, `[` + asJSONString(nestJSON(`"abc123"`, maxJSONDepth), 1) + `]`, `["***"]`},
		// URLs
		{"user info", jsonType, `["postgres://u:abc123@h/db"]`, `["postgres://h/db"]`},
		{"signed URL", jsonType, `["https://s3.example/o?X-Amz-Signature=abc123\u0026part=1"]`, `["https://s3.example/o?***=***\u0026part=1"]`},
		{"relative URL", jsonType, `["/download?token=abc123","?sig=abc123"]`, `["/download?token=***","?sig=***"]`},
		{"fragment", jsonType, `["https://h/#access_token=abc123"]`, `["https://h/#access_token=***"]`},
		{"fragment route", jsonType, `["https://h/#/cb?access_token=abc123"]`, `["https://h/#***=***"]`},
		{"token in a parameter name", jsonType, `["?access_token_abc123=x"]`, `["?***=***"]`},
		{"OAuth callback", jsonType, `["/callback?code=abc123\u0026code=abc123\u0026state=s"]`, `["/callback?code=***\u0026code=***\u0026state=s"]`},
		{"code without state", jsonType, `["/errors?code=404"]`, `["/errors?code=404"]`},
		{"JSON in a parameter", jsonType, `["/d?data=%7B%22access_token%22%3A%22abc123%22%7D"]`, `["/d?data=%7B%22access_token%22%3A%22***%22%7D"]`},
		{"JSON as a parameter name", jsonType, `["/d?%5B%22%3Fsig%3Dabc123%22%5D"]`, `["/d?%5B%22%3Fsig%3D***%22%5D="]`},
		{"URL in a parameter", jsonType, `["/login?next=%2Fd%3Ftoken%3Dabc123"]`, `["/login?next=%2Fd%3Ftoken%3D***"]`},
		{"parameter list", jsonType, `["access_token=abc123\u0026token_type=Bearer"]`, `["access_token=***\u0026token_type=Bearer"]`},
		{"path parameter", jsonType, `["https://h/app;jsessionid=abc123","/app/sid=abc123"]`, `["***","***"]`},
		{"JSON in a path", jsonType, `["/d/%7B%22token%22:%22abc123%22%7D"]`, `["***"]`},
		{"opaque URL with user info", jsonType, `["db:abc123@h?x=1"]`, `["***"]`},
		{"broken URLs", jsonType, `["https://h/%ZZ?access_token=abc123","download/%ZZ?access_token=abc123","#access_token=abc123\u0026bad=%ZZ","a=1;token=abc123"]`, `["***","***","***","***"]`},
		{"plain URL and prose stay", jsonType, `["https://h/a?page=2#top","Why? Because."]`, `["https://h/a?page=2#top","Why? Because."]`},
		// Detection
		{"content type is not trusted", "text/html", `{"token":"abc123"}`, `{"token":"***"}`},
		{"byte order mark", jsonType, "\uFEFF" + `{"token":"abc123"}`, `{"token":"***"}`},
		{"byte order mark, text", "text/plain", "\uFEFF" + `{"token":"abc123"}`, `{"token":"***"}`},
		{"script prefix with a comma", jsonType, ")]}',\n" + `{"token":"abc123"}`, `{"token":"***"}`},
		{"script prefix", jsonType, ")]}'\n" + `{"token":"abc123"}`, `{"token":"***"}`},
		{"while prefix", jsonType, `while(1);{"token":"abc123"}`, `{"token":"***"}`},
		{"for prefix", jsonType, `for(;;);{"token":"abc123"}`, `{"token":"***"}`},
		{"NDJSON", "application/x-ndjson", "{\"token\":\"abc123\"}\n{\"token\":\"abc123\"}\n", "{\"token\":\"***\"}\n{\"token\":\"***\"}"},
		{"stream after null", jsonType, "null\n" + `{"token":"abc123"}`, "null\n" + `{"token":"***"}`},
		{"stream after a boolean", jsonType, `true {"token":"abc123"}`, "true\n" + `{"token":"***"}`},
		{"stream after a number", jsonType, `-1.5 {"token":"abc123"}`, "-1.5\n" + `{"token":"***"}`},
		{"top-level string", jsonType, `"?token=abc123"`, `"?token=***"`},
		// Form bodies
		{"form", formType, "token=abc123&a=1", "token=***&a=1"},
		{"JSON in a form", formType, "data=%7B%22access_token%22%3A%22abc123%22%7D", "data=%7B%22access_token%22%3A%22***%22%7D"},
		{"OAuth code in a form", formType, "code=abc123&redirect_uri=%2Fcb", "code=***&redirect_uri=%2Fcb"},
		{"broken form", formType, "a=%ZZ&token=abc123", "***"},
		{"form labelled as text", "text/plain", "access_token=abc123&token_type=Bearer", "access_token=***&token_type=Bearer"},
		// Text is only redacted by value
		{"HTML", jsonType, `<p class="x">s3cret</p>`, `<p class="x">***</p>`},
		{"text that starts with a word", "text/plain", "not found", "not found"},
		{"text that starts with a number", "text/plain", "5 apples", "5 apples"},
		{"empty", jsonType, "", ""},
		// The connection's own secret
		{"secret value", jsonType, `{"echo":"s3cret"}`, `{"echo":"***"}`},
		{"secret with escapes", jsonType, `{"echo":"s3cr\u0065t"}`, `{"echo":"***"}`},
		{"secret with escapes in a key", jsonType, `{"s3cr\u0065t":1}`, `{"***":1}`},
		{"big numbers keep their digits", jsonType, `{"id":9007199254740993}`, `{"id":9007199254740993}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, stopped := previewBody([]byte(tt.body), tt.contentType, maxSummaryBodyChars, redactWords("s3cret"), numberSecrets{})
			if got != tt.want {
				t.Errorf("preview = %s\nwant      %s", got, tt.want)
			}
			if strings.Contains(got, issued) {
				t.Errorf("preview shows the issued token: %s", got)
			}
			if stopped != "" && stopped != previewKey {
				t.Errorf("preview stopped: %q", stopped)
			}
		})
	}
}

// A secret can hold JSON punctuation or be a number, and an upstream can echo
// it as JSON of its own.
func TestPreviewBodyRedactsSecretsAcrossTokens(t *testing.T) {
	for secret, body := range map[string]string{
		`{"kid": "k1", "n": 7}`: `{"echo":{"kid": "k1", "n": 7},"ok":1}`,
		"123456":                `{"echo":123456,"ok":1}`,
	} {
		if got, _ := previewBody([]byte(body), jsonType, 100, redactWords(secret), numberSecrets{}); got != `{"echo":"***","ok":1}` {
			t.Errorf("preview = %s, want the secret %s masked", got, secret)
		}
	}
}

func TestPreviewBodyStops(t *testing.T) {
	long := strings.Repeat("a", maxPreviewedBytes)
	tests := []struct {
		name, contentType, body, want string
		wantReason                    previewChange
	}{
		{"broken value", jsonType, `{"a":1,"token":abc123}`, `{"a":1…`, previewInvalidJSON},
		{"cut value", jsonType, `[1,{"a":"x","b":"abc123`, `[1,{"a":"x"…`, previewInvalidJSON},
		{"nothing readable", jsonType, `{abc123`, `{…`, previewInvalidJSON},
		{"code whose state may be missing", jsonType, `{"code":"abc123","x":`, `{"code":"***"…`, previewInvalidJSON},
		{"value whose label may be missing", jsonType, `{"value":"abc123","x":`, `{"value":"***"…`, previewInvalidJSON},
		{"list whose label may be missing", jsonType, `{"data":[{"id":1,"token":"abc123"}],`, `{"data":[{"id":1,"token":"***"}]…`, previewInvalidJSON},
		{"nested too deeply", jsonType, nestJSON(`"abc123"`, maxJSONDepth+1), strings.Repeat("[", maxJSONDepth) + "…", previewLimit},
		{"too large", jsonType, `{"id":1,"token":"` + long + `"}`, `{"id":1…`, previewLimit},
		{"form too large", formType, "id=1&code=abc123&x=" + long, "id=1&code=***…", ""},
		{"long, not stopped", jsonType, `["` + long[:3000] + `"]`, `["` + long[:98] + "…", ""},
		{"cut before it breaks", jsonType, `["` + long[:3000] + `",`, `["` + long[:98] + "…", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reason := previewBody([]byte(tt.body), tt.contentType, 100, redactWords("s3cret"), numberSecrets{})
			if reason == previewKey {
				reason = ""
			}
			if got != tt.want || reason != tt.wantReason {
				t.Errorf("preview = %.120s (%q)\nwant      %s (%q)", got, reason, tt.want, tt.wantReason)
			}
		})
	}
}

func TestDeepestJSONIsShown(t *testing.T) {
	body := nestJSON("1", maxJSONDepth)
	if got, reason := previewBody([]byte(body), jsonType, 1000, redactWords("s3cret"), numberSecrets{}); got != body || reason != "" {
		t.Errorf("preview = %s (%q), want it whole", got, reason)
	}
}

// Strings in strings can't make a preview examine a body over and over.
func TestPreviewBodyBudget(t *testing.T) {
	m := newBodyMasker(redactWords("s3cret"), numberSecrets{})
	m.budget = 20
	for range 2 {
		m.text("?page=1&size=2", 0)
	}
	if got := m.text("?token=abc123", 0); got != masked {
		t.Errorf("text after the budget = %q, want it masked", got)
	}
}

func TestPreviewsAreCounted(t *testing.T) {
	metrics := newRuntimeMetrics(prometheus.NewRegistry())
	p := bodyPreviewer{redact: redactWords("s3cret"), metrics: metrics}
	for _, body := range []string{`{"a":1}`, `{"token":"x"}`, `{"a":`, nestJSON("1", maxJSONDepth+1)} {
		_, stopped := p.quote([]byte(body), jsonType, 100, previewInspect)
		if stopped == previewKey {
			t.Error("a masked key is not a reason to stop")
		}
	}
	p.errorSnippet([]byte(`{"token":"x"}`), jsonType)

	want := map[previewSite]map[previewChange]float64{
		previewInspect: {previewKey: 1, previewInvalidJSON: 1, previewLimit: 1},
		previewError:   {previewKey: 1},
	}
	for site, changes := range want {
		for change, n := range changes {
			if got := testutil.ToFloat64(metrics.previews.WithLabelValues(string(site), string(change))); got != n {
				t.Errorf("entire_preview_masked_total{site=%q,kind=%q} = %v, want %v", site, change, got, n)
			}
		}
	}
	if got := testutil.CollectAndCount(metrics.previews); got != 4 {
		t.Errorf("%d series, want 4", got)
	}
}

// SEC-INSP-06: the inspect route's own error masks the body and the URLs of a
// failed redirect; every other caller's error names neither.
func TestInspectErrorsMaskCredentials(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{"error body", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"session":"abc123","message":"expired"}`))
		}, `returned 400: {"session":"***","message":"expired"}`},
		{"media type", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/abc123")
			_, _ = w.Write([]byte("hello"))
		}, "expected a JSON response but got other: hello"},
		{"redirect", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "http://127.0.0.1:1/cb?access_token=abc123&page=2")
			w.WriteHeader(http.StatusFound)
		}, `Get "http://127.0.0.1:1/cb?access_token=***&page=2": `},
		{"malformed redirect", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "https://%zz/?access_token=abc123")
			w.WriteHeader(http.StatusFound)
		}, "failed to parse Location header"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()
			ds := newDS(t, srv.URL, map[string]any{}, nil)
			if got := inspectedError(t, ds, `{"queryId":"raw"}`); !strings.Contains(got, tt.want) || strings.Contains(got, issued) {
				t.Errorf("error = %s\nwant it to contain %s and no token", got, tt.want)
			}
		})
	}
}

// FuzzScanJSON checks that the scanner agrees with encoding/json on what is
// valid JSON.
func FuzzScanJSON(f *testing.F) {
	for _, s := range []string{`{"a":[1,true,null,"\u00e9"]}`, `[1,]`, `{"a":1,}`, `01`, `"\x"`, `{}{}`, "1 2", `{"a" :-1e5}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if strings.Contains(s, masked) || strings.Count(s, "{")+strings.Count(s, "[") > maxJSONDepth || !utf8.ValidString(s) {
			t.Skip()
		}
		values, err := scanJSON(s, 0)
		if got, want := err == nil && len(values) == 1, json.Valid([]byte(s)); got != want {
			t.Fatalf("scanJSON(%q) = %d values, %v; json.Valid says %v", s, len(values), err, want)
		}
	})
}

// plantedToken is what FuzzPreviewBody looks for: no input holds it already.
const plantedToken = "Zq7ISSUEDx9"

// FuzzPreviewBody plants an issued token under a credential-like name, wraps
// it the ways an upstream can, and checks that no preview shows it. It also
// checks that JSON no rule applies to comes back unchanged.
func FuzzPreviewBody(f *testing.F) {
	f.Add([]byte(`{"a":1}`), "note", uint64(1))
	f.Add([]byte("null\n"), "a?b=%zz", uint64(2))
	f.Add([]byte(`{"a":`), `{"x":`, uint64(3))
	f.Fuzz(func(t *testing.T, noise []byte, text string, seed uint64) {
		if strings.Contains(string(noise)+text, plantedToken) || len(noise) > 1<<12 || len(text) > 1<<10 {
			t.Skip()
		}
		random := rand.New(rand.NewPCG(seed, 0))
		for name, body := range map[string]string{
			"wrapped":      wrapCredential(random, text),
			"after noise":  string(noise) + "\n" + wrapCredential(random, text),
			"cut":          cutAnywhere(random, wrapCredential(random, text)),
			"in one array": `[` + asJSONString(text, 1) + `,` + wrapCredential(random, text) + `]`,
		} {
			// Text around JSON makes it text, which is only redacted by value.
			if !looksLikeJSON(trimJSONPrefix(strings.ToValidUTF8(body, ""))) {
				continue
			}
			got, _ := previewBody([]byte(body), "", maxSummaryBodyChars, redactWords("s3cret"), numberSecrets{})
			if strings.Contains(got, plantedToken) {
				t.Fatalf("%s: preview of %q shows the token: %q", name, body, got)
			}
			if !utf8.ValidString(got) || utf8.RuneCountInString(got) > maxSummaryBodyChars+1 {
				t.Fatalf("%s: preview is too long or not UTF-8: %q", name, got)
			}
		}

		raw, err := json.Marshal(plainJSON(random, 0))
		if err != nil {
			t.Fatal(err)
		}
		got, change := previewBody(raw, "", 1<<20, redactWords("s3cret"), numberSecrets{})
		if change != "" || !reflect.DeepEqual(decodeAny(t, got), decodeAny(t, string(raw))) {
			t.Fatalf("preview changed %s to %s (%q)", raw, got, change)
		}
	})
}

// wrapCredential returns a JSON value that holds plantedToken under a
// credential-like name, below up to three layers of nesting.
func wrapCredential(random *rand.Rand, text string) string {
	const token = plantedToken
	quoted := asJSONString(text, 1)
	names := []string{"access_token", "clientSecret", "X-Api-Key", "session id", "otp", "SAMLResponse", "sig"}
	name := names[random.IntN(len(names))]
	leaves := []string{
		fmt.Sprintf(`{%s:%s,%q:%q}`, quoted, quoted, name, token),
		fmt.Sprintf(`{%q:{%q:%s}}`, name, token, quoted),
		fmt.Sprintf(`{"value":%q,"name":%q}`, token, name),
		fmt.Sprintf(`{"code":%q,"state":%s}`, token, quoted),
		asJSONString("/p?"+url.Values{"q": {text}, name: {token}}.Encode(), 1),
		asJSONString("https://user:"+token+"@h/#"+url.Values{name: {token}}.Encode(), 1),
	}
	out := leaves[random.IntN(len(leaves))]
	for range random.IntN(4) {
		switch random.IntN(4) {
		case 0:
			out = `{"items":[` + quoted + `,` + out + `]}`
		case 1:
			out = asJSONString(out, 1)
		case 2:
			out = asJSONString("/p?data="+url.QueryEscape(out), 1)
		default:
			out = `{"a":` + out + `}`
		}
	}
	return out
}

func cutAnywhere(random *rand.Rand, s string) string { return s[:random.IntN(len(s)+1)] }

// plainJSON is a random JSON value that no masking rule applies to.
func plainJSON(random *rand.Rand, depth int) any {
	texts := []string{"", "plain text", "é\"\\\n<b>", "10:30", "a.b@c.example", "x/y"}
	kind := random.IntN(7)
	if depth > 4 {
		kind %= 5
	}
	switch kind {
	case 0:
		return nil
	case 1:
		return random.IntN(2) == 0
	case 2:
		return json.Number(fmt.Sprint(random.Uint64()))
	case 3:
		return json.Number(fmt.Sprintf("%d.5e-7", random.IntN(100)))
	case 4:
		return texts[random.IntN(len(texts))]
	case 5:
		items := make([]any, random.IntN(4))
		for i := range items {
			items[i] = plainJSON(random, depth+1)
		}
		return items
	default:
		names := []string{"id", "name", "author", "value", "token_type", "é key", "code"}
		members := map[string]any{}
		for range random.IntN(4) {
			members[names[random.IntN(len(names))]] = plainJSON(random, depth+1)
		}
		return members
	}
}

func decodeAny(t *testing.T, s string) any {
	t.Helper()
	v, err := unmarshalKeepingNumbers([]byte(s))
	if err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return v
}

// BenchmarkPreviewBody measures the largest bodies a preview reads. The work
// must stay linear in maxPreviewedBytes: see TestPreviewBodyAllocations.
func BenchmarkPreviewBody(b *testing.B) {
	for name, body := range largeBodies() {
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			for b.Loop() {
				previewBody(body, jsonType, maxSummaryBodyChars, redactWords("s3cret"), numberSecrets{})
			}
		})
	}
}

func largeBodies() map[string][]byte {
	row := `{"id":1,"url":"https://h/a?page=2&sort=name","access_token":"abc123"},`
	rows := strings.Repeat(row, maxPreviewedBytes/len(row))
	deep := nestJSON(`"x"`, maxJSONDepth) + "\n"
	return map[string][]byte{
		"rows":           []byte("[" + rows[:len(rows)-1] + "]"),
		"masked subtree": []byte(`{"token":[` + rows[:len(rows)-1] + `]}`),
		"deep":           []byte(strings.Repeat(deep, maxPreviewedBytes/len(deep))),
		"nested URLs":    []byte(`["` + strings.Repeat("?a=", maxPreviewedBytes/3-1) + `"]`),
	}
}

// TestPreviewBodyAllocations is the regression guard of the benchmark: memory
// stays within a fixed multiple of the bytes read, about twice what it took
// when this was written.
func TestPreviewBodyAllocations(t *testing.T) {
	limits := map[string]uint64{"rows": 200, "masked subtree": 200, "deep": 200, "nested URLs": 1000}
	for name, body := range largeBodies() {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		previewBody(body, jsonType, maxSummaryBodyChars, redactWords("s3cret"), numberSecrets{})
		runtime.ReadMemStats(&after)
		if perByte := (after.TotalAlloc - before.TotalAlloc) / maxPreviewedBytes; perByte > limits[name] {
			t.Errorf("%s: %d bytes allocated per byte read, want at most %d", name, perByte, limits[name])
		}
	}
}
