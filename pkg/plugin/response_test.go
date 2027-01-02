package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"

	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

func TestDecodeJSON(t *testing.T) {
	cases := map[string]struct {
		body, contentType string
		want              any
		wantErr           string
	}{
		"object":                       {body: `{"a":1}`, contentType: "application/json", want: map[string]any{"a": json.Number("1")}},
		"array with charset":           {body: `[1]`, contentType: "application/json; charset=utf-8", want: []any{json.Number("1")}},
		"JSON labelled as text":        {body: `{"a":1}`, contentType: "text/plain", want: map[string]any{"a": json.Number("1")}},
		"JSON without a content type":  {body: `"x"`, want: "x"},
		"byte order mark":              {body: "\uFEFF{\"a\":1}", contentType: "application/json", want: map[string]any{"a": json.Number("1")}},
		"empty body":                   {body: "", contentType: "application/json", want: nil},
		"whitespace body":              {body: " \n", contentType: "text/html", want: nil},
		"HTML page":                    {body: "<html><body>Sign in</body></html>", contentType: "text/html; charset=utf-8", wantErr: `expected a JSON response but got text/html; charset=utf-8: <html><body>Sign in</body></html>`},
		"CSV":                          {body: "a,b\n1,2", contentType: "text/csv", wantErr: `got text/csv: a,b`},
		"text without a content type":  {body: "OK", wantErr: "expected a JSON response but got no content type: OK"},
		"malformed content type":       {body: "OK", contentType: "Text/Plain;;", wantErr: `got text/plain: OK`},
		"broken JSON":                  {body: `{"a":`, contentType: "application/json", wantErr: "the application/json response is not valid JSON: unexpected end of JSON input"},
		"broken problem+json":          {body: `{"a"}`, contentType: "application/problem+json", wantErr: "the application/problem+json response is not valid JSON"},
		"broken text/json":             {body: `nope`, contentType: "text/json", wantErr: "the other response is not valid JSON"},
		"long non-JSON body truncated": {body: strings.Repeat("é", 500), contentType: "text/plain", wantErr: strings.Repeat("é", maxErrorBodyChars) + "…"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := decodeJSON([]byte(c.body), c.contentType, bodyPreviewer{redact: redactWords("s3cret"), metrics: nopMetrics{}}.errorSnippet)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("error = %v, want containing %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !jsonEqual(got, c.want) {
				t.Fatalf("decodeJSON = %#v, want %#v", got, c.want)
			}
		})
	}
}

func jsonEqual(a, b any) bool {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k := range x {
			if !jsonEqual(x[k], y[k]) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !jsonEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	default:
		return a == b
	}
}

func TestReadBody(t *testing.T) {
	cases := map[string]struct {
		size, limit int64
		wantErr     string
	}{
		"under the limit":   {size: 10, limit: 11},
		"at the limit":      {size: 11, limit: 11},
		"over the limit":    {size: 12, limit: 11, wantErr: "response is too large: the limit is 11 bytes"},
		"MiB limit message": {size: 2 << 20, limit: 1 << 20, wantErr: "the limit is 1 MiB"},
		"KiB limit message": {size: 4 << 10, limit: 2 << 10, wantErr: "the limit is 2 KiB"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b, err := readBody(strings.NewReader(strings.Repeat("x", int(c.size))), c.limit)
			if c.wantErr != "" {
				if !errors.Is(err, errResponseTooLarge) || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("error = %v, want containing %q", err, c.wantErr)
				}
				return
			}
			if err != nil || int64(len(b)) != c.size {
				t.Fatalf("readBody = %d bytes, %v; want %d bytes", len(b), err, c.size)
			}
		})
	}
}

func TestQueryResponseErrors(t *testing.T) {
	cases := map[string]struct {
		status      int
		contentType string
		body        string
		wantErr     string // for everyone
		wantDetail  string // on the inspect route
	}{
		"login page instead of JSON": {http.StatusOK, "text/html", "<html>login</html>", "upstream returned HTTP 200 with text/html that isn't valid JSON (details hidden)", `returned 200: expected a JSON response but got text/html: <html>login</html>`},
		"invalid JSON":               {http.StatusOK, "application/json", `{"a":`, "upstream returned HTTP 200 with application/json that isn't valid JSON (details hidden)", "returned 200: the application/json response is not valid JSON"},
		"upstream error":             {http.StatusServiceUnavailable, "text/plain", "down for maintenance", "upstream returned HTTP 503 (text/plain, 20 bytes, details hidden)", "returned 503: down for maintenance"},
		"upstream error, no body":    {http.StatusInternalServerError, "", "", "upstream returned HTTP 500 (empty body)", "returned 500: (empty body)"},
		"secret echoed in the body":  {http.StatusOK, "text/plain", "key k1-secret rejected", "upstream returned HTTP 200 with text/plain that isn't valid JSON (details hidden)", "key *** rejected"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if c.contentType != "" {
					w.Header().Set("Content-Type", c.contentType)
				}
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()
			ds := newDS(t, srv.URL, map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": "k1-secret"})

			res := run(t, ds, `{"queryId":"raw"}`)
			if res.Error == nil || res.Error.Error() != c.wantErr {
				t.Fatalf("error = %v, want %q", res.Error, c.wantErr)
			}
			if detail := inspectedError(t, ds, `{"queryId":"raw"}`); !strings.Contains(detail, c.wantDetail) || strings.Contains(detail, "k1-secret") {
				t.Fatalf("detail = %q, want containing %q and no secret", detail, c.wantDetail)
			}
			if res.ErrorSource != backend.ErrorSourceDownstream {
				t.Fatalf("error source = %q, want downstream", res.ErrorSource)
			}
		})
	}
}

func TestQueryFailsCleanlyOnOversizedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`["`))
		chunk := []byte(strings.Repeat("x", 1<<20))
		for range maxResponseBytes>>20 + 1 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
		_, _ = w.Write([]byte(`"]`))
	}))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{}, nil)

	res := run(t, ds, `{"queryId":"raw"}`)
	if res.Error == nil || !strings.Contains(res.Error.Error(), "response too large (the limit is 20 MiB)") {
		t.Fatalf("error = %v, want a size-limit error", res.Error)
	}
}

func TestTimeColumnsAcceptEveryFormat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"users":[
			{"name":"rfc","last_seen":"2025-12-01T11:00:00+01:00"},
			{"name":"sec","last_seen":1764583200},
			{"name":"ms","last_seen":1764583200000},
			{"name":"text","last_seen":"1764583200"},
			{"name":"bad","last_seen":"soon"}
		]}`))
	}))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{"authType": "none", "config": map[string]any{"team": "core"}}, nil)

	res := run(t, ds, `{"queryId":"users"}`)
	if res.Error != nil {
		t.Fatalf("query failed: %v", res.Error)
	}
	seen := res.Frames[0].Fields[2]
	for i := range 4 {
		v, ok := seen.ConcreteAt(i)
		if !ok || v.(interface{ Unix() int64 }).Unix() != 1764583200 {
			t.Fatalf("row %d: time = %v, want 2025-12-01T10:00:00Z", i, v)
		}
	}
	if _, ok := seen.ConcreteAt(4); ok {
		t.Fatal("an unparseable time should be null")
	}
}

// A few megabytes of sparse JSON must not turn into gigabytes of cells
// (HTTP-NFR-07): the size is checked before any column is allocated.
func TestToFrameBoundsCells(t *testing.T) {
	sparse := func(columns, rows int) string {
		first := make(map[string]int, columns)
		for i := range columns {
			first[fmt.Sprintf("k%d", i)] = i
		}
		b, err := json.Marshal(first)
		if err != nil {
			t.Fatal(err)
		}
		return "[" + string(b) + strings.Repeat(",{}", rows-1) + "]"
	}
	tests := []struct {
		name          string
		columns, rows int
		want          string
	}{
		{"sparse rows", 10_000, 100_000, "100000 rows × 10000 columns"},
		{"one cell row over the limit", 5_000, 1_001, "1001 rows × 5000 columns"},
		{"too many columns", 10_001, 1, "10001 columns"},
		{"at the limit", 5_000, 1_000, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frame, err := toFrame("q", manifest.Frame{Rows: "$"}, decodeBody(t, sparse(tt.columns, tt.rows)), nil)
			if tt.want != "" {
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.want)
				}
				return
			}
			if err != nil || len(frame.Fields) != tt.columns || frame.Fields[0].Len() != tt.rows {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
