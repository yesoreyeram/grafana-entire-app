package plugin

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/grafana/grafana-plugin-sdk-go/data"
)

// redactWords replaces each word with *** like Datasource.redact does with secrets.
func redactWords(words ...string) redactFunc {
	return func(s string) string {
		for _, w := range words {
			s = strings.ReplaceAll(s, w, masked)
		}
		return s
	}
}

func TestCredentialsOf(t *testing.T) {
	tests := []struct {
		name        string
		auth        string
		wantHeaders []string
		wantParam   string
	}{
		{"default api key header", `{"types":["apiKey"]}`, []string{"Authorization", "Proxy-Authorization", "X-Api-Key"}, ""},
		{"named api key header", `{"types":["apiKey"],"apiKey":{"in":"header","name":"x-token"}}`, []string{"Authorization", "X-Token"}, ""},
		{"api key in query", `{"types":["apiKey"],"apiKey":{"in":"query","name":"key"}}`, []string{"Authorization", "Proxy-Authorization"}, "key"},
		{"basic", `{"types":["basic"]}`, []string{"Authorization", "X-Api-Key"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mustManifest(t, `{"name":"c","auth":`+tt.auth+`,"queries":[{"id":"q","request":{"path":"/"}}]}`)
			got := credentialsOf(m)
			for _, h := range tt.wantHeaders {
				if !got.headers[h] {
					t.Errorf("header %s is not a credential: %v", h, got.headers)
				}
			}
			if got.queryParam != tt.wantParam {
				t.Errorf("queryParam = %q, want %q", got.queryParam, tt.wantParam)
			}
		})
	}
}

func TestSummaryURL(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		keyParam string
		secrets  []string
		want     string
	}{
		{"plain", "https://api.example.com/v1/items?limit=5", "", nil, "https://api.example.com/v1/items?limit=5"},
		{"user info is dropped", "https://bob:pw@api.example.com/", "", nil, "https://api.example.com/"},
		{"short key masked by name", "https://api.example.com/?key=k&q=1", "key", nil, "https://api.example.com/?key=%2A%2A%2A&q=1"},
		{"absent key param is not added", "https://api.example.com/?q=1", "key", nil, "https://api.example.com/?q=1"},
		{"secret in path redacted", "https://api.example.com/tenants/s3cret/items", "", []string{"s3cret"}, "https://api.example.com/tenants/***/items"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := url.Parse(tt.raw)
			if err != nil {
				t.Fatal(err)
			}
			if got := summaryURL(u, tt.keyParam, redactWords(tt.secrets...)); got != tt.want {
				t.Fatalf("summaryURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSummaryHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("Authorization", "Basic Ym9iOnB3")
	h.Set("X-Api-Key", "k")
	h.Set("X-Tenant", "tenant-s3cret")
	h.Set("Accept", "application/json")
	h.Add("X-Multi", "a")
	h.Add("X-Multi", "b")
	creds := map[string]bool{"Authorization": true, "X-Api-Key": true}

	got := summaryHeaders(h, creds, redactWords("s3cret"))
	want := []headerSummary{
		{"Accept", "application/json"},
		{"Authorization", masked},
		{"X-Api-Key", masked},
		{"X-Multi", "a, b"},
		{"X-Tenant", "tenant-***"},
	}
	if len(got) != len(want) {
		t.Fatalf("summaryHeaders() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("header %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestSummaryBody(t *testing.T) {
	long := strings.Repeat("é", maxSummaryBodyChars+10)
	tests := []struct {
		name string
		body string
		want string
	}{
		{"no body", "", ""},
		{"redacted", `{"token":"s3cret"}`, `{"token":"***"}`},
		{"truncated on a rune boundary", long, strings.Repeat("é", maxSummaryBodyChars) + "…"},
		{"secret straddling the cut", strings.Repeat("a", maxSummaryBodyChars-2) + "s3cret", strings.Repeat("a", maxSummaryBodyChars-2) + "**…"},
		{"longer than the read limit", strings.Repeat("d", maxQuotedRequestBytes+10), strings.Repeat("d", maxSummaryBodyChars) + "…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body io.Reader
			if tt.body != "" {
				body = strings.NewReader(tt.body)
			}
			req := httptest.NewRequest(http.MethodPost, "https://api.example.com/", body)
			req.GetBody = nil
			if tt.body != "" {
				req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(tt.body)), nil }
			}
			got := summaryBody(req, redactWords("s3cret"))
			if got != tt.want || !utf8.ValidString(got) {
				t.Fatalf("summaryBody() = %.40q…, want %.40q…", got, tt.want)
			}
			if tt.body != "" {
				rest, _ := io.ReadAll(req.Body)
				if string(rest) != tt.body {
					t.Fatal("summaryBody consumed the request body")
				}
			}
		})
	}
}

// customMeta returns the Test tab's request and response summaries of a frame.
func customMeta(t *testing.T, f *data.Frame) (requestSummary, responseSummary) {
	t.Helper()
	if f.Meta == nil {
		t.Fatal("frame has no meta")
	}
	custom, ok := f.Meta.Custom.(map[string]any)
	if !ok {
		t.Fatalf("custom meta = %T", f.Meta.Custom)
	}
	req, ok := custom["request"].(requestSummary)
	if !ok {
		t.Fatalf("request summary = %T", custom["request"])
	}
	res, ok := custom["response"].(responseSummary)
	if !ok {
		t.Fatalf("response summary = %T", custom["response"])
	}
	return req, res
}

func TestQueryReportsTheRedactedRequest(t *testing.T) {
	const manifestJSON = `{"name":"demo","auth":{"types":["apiKey"],"apiKey":{"in":"query","name":"key"}},
		"connection":{"fields":[{"key":"tenant","type":"secret"}]},
		"queries":[{"id":"q","request":{"method":"POST","path":"/t/${config.tenant}","headers":{"X-Tenant":"${config.tenant}"},
		"body":"{\"tenant\":\"${config.tenant}\"}"}}]}`
	tests := []struct {
		name       string
		status     int
		body       string
		wantError  bool
		wantStatus int
	}{
		{"success", http.StatusOK, `[{"a":1}]`, false, http.StatusOK},
		{"upstream error", http.StatusUnauthorized, `{"error":"bad key"}`, true, http.StatusUnauthorized},
		{"invalid JSON", http.StatusOK, `not json`, true, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			ds := newDS(t, srv.URL, map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": "key-s3cret", "config.tenant": "tenant-s3cret"})
			ds.source = staticSource{mustManifest(t, manifestJSON)}

			res := run(t, ds, `{"queryId":"q"}`)
			if (res.Error != nil) != tt.wantError {
				t.Fatalf("error = %v, want error %v", res.Error, tt.wantError)
			}
			if len(res.Frames) != 1 {
				t.Fatalf("got %d frames, want 1 carrying the request summary", len(res.Frames))
			}
			req, resp := customMeta(t, res.Frames[0])
			if req.Method != http.MethodPost || !strings.HasPrefix(req.URL, srv.URL+"/t/***?key=") {
				t.Errorf("request = %s %s", req.Method, req.URL)
			}
			if req.Body != `{"tenant":"***"}` {
				t.Errorf("body = %q", req.Body)
			}
			if resp.Status != tt.wantStatus || resp.Bytes != len(tt.body) || resp.DurationMs < 0 {
				t.Errorf("response = %+v, want status %d and %d bytes", resp, tt.wantStatus, len(tt.body))
			}
			raw, err := json.Marshal(res.Frames[0])
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "s3cret") {
				t.Fatalf("frame leaks a secret: %s", raw)
			}
			if !strings.Contains(string(raw), `"X-Tenant","value":"***"`) {
				t.Fatalf("frame lacks the redacted header: %s", raw)
			}
		})
	}
}

func TestQueryWithoutResponseHasNoStatus(t *testing.T) {
	ds := newDS(t, "http://127.0.0.1:1", map[string]any{"authType": "basic", "username": "bob"}, map[string]string{"password": "pw-s3cret"})

	res := run(t, ds, `{"queryId":"raw"}`)
	if res.Error == nil || len(res.Frames) != 1 {
		t.Fatalf("want an error with the request summary, got %+v", res)
	}
	req, resp := customMeta(t, res.Frames[0])
	if resp.Status != 0 || resp.Bytes != 0 {
		t.Errorf("response = %+v, want no status", resp)
	}
	for _, h := range req.Headers {
		if h.Name == "Authorization" && h.Value != masked {
			t.Errorf("Authorization = %q, want %s", h.Value, masked)
		}
	}
}

func TestPreview(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"empty", "", ""},
		{"short", `{"ok":true}`, `{"ok":true}`},
		{"redacted", `{"echo":"s3cret"}`, `{"echo":"***"}`},
		{"invalid UTF-8 dropped", "a\xffb", "ab"},
		{"cut after redaction", strings.Repeat("b", maxSummaryBodyChars-1) + "s3cret tail", strings.Repeat("b", maxSummaryBodyChars-1) + "*…"},
		{"longer than the redaction window", strings.Repeat("c", 100<<10), strings.Repeat("c", maxSummaryBodyChars) + "…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := preview([]byte(tt.body), redactWords("s3cret"))
			if got != tt.want || !utf8.ValidString(got) {
				t.Fatalf("preview() = %.60q…, want %.60q…", got, tt.want)
			}
			if strings.Contains(got, "s3c") {
				t.Fatalf("preview leaks the start of a secret: %q", got)
			}
		})
	}
}

func TestResponseSummaryInspect(t *testing.T) {
	creds := credentials{headers: map[string]bool{"Authorization": true, "X-Api-Key": true}}
	res := upstreamResponse{
		status: http.StatusOK,
		header: http.Header{
			"Content-Type": {"application/json"},
			"Set-Cookie":   {"session=abc", "csrf=def"},
			"X-Api-Key":    {"echoed"},
			"X-Request-Id": {"req-s3cret-1"},
		},
		raw: []byte(`{"token":"s3cret","n":1}`),
	}
	var got responseSummary
	got.inspect(res, creds, redactWords("s3cret"))

	want := []headerSummary{
		{"Content-Type", "application/json"},
		{"Set-Cookie", masked},
		{"X-Api-Key", masked},
		{"X-Request-Id", "req-***-1"},
	}
	if len(got.Headers) != len(want) {
		t.Fatalf("headers = %v, want %v", got.Headers, want)
	}
	for i := range want {
		if got.Headers[i] != want[i] {
			t.Errorf("header %d = %v, want %v", i, got.Headers[i], want[i])
		}
	}
	if got.Body != `{"token":"***","n":1}` {
		t.Errorf("body = %q", got.Body)
	}

	var none responseSummary
	none.inspect(upstreamResponse{}, creds, redactWords("s3cret"))
	if none.Headers != nil || none.Body != "" {
		t.Errorf("no response: summary = %+v, want no headers or body", none)
	}
}

func TestQueryInspectReportsTheRedactedResponse(t *testing.T) {
	tests := []struct {
		name        string
		query       string
		status      int
		body        string
		wantDetails bool
	}{
		{"dashboard query", `{"queryId":"raw"}`, http.StatusOK, `[{"key":"pw-s3cret"}]`, false},
		{"inspected success", `{"queryId":"raw","inspect":true}`, http.StatusOK, `[{"key":"pw-s3cret"}]`, true},
		{"inspected upstream error", `{"queryId":"raw","inspect":true}`, http.StatusBadGateway, `{"error":"pw-s3cret rejected"}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Set-Cookie", "sid=cookie-value")
				w.Header().Set("X-Trace", "pw-s3cret")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			ds := newDS(t, srv.URL, map[string]any{"authType": "basic", "username": "bob"}, map[string]string{"password": "pw-s3cret"})

			res := run(t, ds, tt.query)
			if len(res.Frames) != 1 {
				t.Fatalf("got %d frames, want 1", len(res.Frames))
			}
			_, resp := customMeta(t, res.Frames[0])
			if got := resp.Body != "" && len(resp.Headers) > 0; got != tt.wantDetails {
				t.Fatalf("response details = %+v, want details %v", resp, tt.wantDetails)
			}
			// The rows are the upstream's data, shown as returned; the
			// summaries must not echo a secret.
			raw, err := json.Marshal(res.Frames[0].Meta)
			if err != nil {
				t.Fatal(err)
			}
			for _, leak := range []string{"s3cret", "cookie-value"} {
				if strings.Contains(string(raw), leak) {
					t.Fatalf("frame meta leaks %q: %s", leak, raw)
				}
			}
			if tt.wantDetails && !strings.Contains(string(raw), `"X-Trace","value":"***"`) {
				t.Fatalf("frame meta lacks the redacted response header: %s", raw)
			}
		})
	}
}

// FuzzPreview checks that a preview is valid UTF-8, never longer than the
// limit plus the ellipsis and never contains a secret, wherever it sits.
func FuzzPreview(f *testing.F) {
	f.Add([]byte(`{"token":"s3cret"}`), "s3cret")
	f.Add([]byte(strings.Repeat("é", maxSummaryBodyChars)+"key-123"), "key-123")
	f.Add([]byte("a\xffb\xfekey"), "key")
	f.Fuzz(func(t *testing.T, body []byte, secret string) {
		if len(secret) < 3 || len(secret) > 1<<10 || strings.Contains(secret, "*") || !utf8.ValidString(secret) {
			t.Skip()
		}
		got := preview(body, redactWords(secret))
		if !utf8.ValidString(got) {
			t.Fatalf("preview is not valid UTF-8: %q", got)
		}
		if n := utf8.RuneCountInString(strings.TrimSuffix(got, "…")); n > maxSummaryBodyChars {
			t.Fatalf("preview has %d runes, limit %d", n, maxSummaryBodyChars)
		}
		if strings.Contains(got, secret) {
			t.Fatalf("preview contains the secret %q: %q", secret, got)
		}
	})
}
