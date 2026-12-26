package plugin

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// SEC-INSP-04: a listed header shows only words of its own vocabulary.
func TestResponseHeaderValues(t *testing.T) {
	const notAllowed = ""
	tests := []struct {
		name, header string
		lines        []string
		want         string
	}{
		{"media type", "Content-Type", []string{"Application/JSON; charset=UTF-8"}, "application/json; charset=utf-8"},
		{"media type parameter dropped", "Content-Type", []string{"text/plain; access_token=abc123"}, "text/plain"},
		{"unknown media type", "Content-Type", []string{"application/abc123"}, "other"},
		{"empty media type", "Content-Type", []string{" "}, notAllowed},
		{"repeated media type", "Content-Type", []string{"text/plain", "text/plain"}, notAllowed},
		{"encodings in a fixed order", "Content-Encoding", []string{"BR, gzip"}, "gzip, br"},
		{"too many encodings", "Content-Encoding", []string{"gzip, br, zstd"}, notAllowed},
		{"repeated encoding", "Content-Encoding", []string{"gzip, gzip"}, notAllowed},
		{"unknown encoding", "Content-Encoding", []string{"abc123"}, notAllowed},
		{"encoding with an argument", "Content-Encoding", []string{"gzip=abc123"}, notAllowed},
		{"accept ranges", "Accept-Ranges", []string{"bytes"}, "bytes"},
		{"accept ranges list", "Accept-Ranges", []string{"bytes, none"}, notAllowed},
		{"cache directives without arguments", "Cache-Control", []string{`max-age=123456, Private="abc123", no-cache`}, "max-age, no-cache, private"},
		{"unknown cache directive", "Cache-Control", []string{"no-store, abc123"}, notAllowed},
		{"repeated cache directive", "Cache-Control", []string{"max-age=1, max-age=2"}, notAllowed},
		{"cache directives on two lines", "Cache-Control", []string{"no-store", "private"}, notAllowed},
		{"empty cache directives", "Cache-Control", []string{""}, notAllowed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, others := summarizeResponseHeaders(http.Header{tt.header: tt.lines}, nil, redactWords("s3cret"))

			want := headerSummary{Name: tt.header, Value: tt.want}
			if tt.want == notAllowed {
				want.Value, want.Hidden = masked, hiddenNotAllowed
			}
			if len(got) != 1 || got[0] != want || others != 0 {
				t.Errorf("headers = %+v and %d others, want %+v", got, others, want)
			}
		})
	}
}

func TestResponseHeadersNameOnlyWhatIsListed(t *testing.T) {
	h := http.Header{}
	for _, name := range []string{
		"Content-Length", "Content-Range", "Age", "Retry-After", "Date", "Expires", "Last-Modified", "Vary",
		"RateLimit", "RateLimit-Policy", "RateLimit-Limit", "RateLimit-Remaining", "RateLimit-Reset",
	} {
		h.Set(name, "123456")
	}
	named := len(h)
	for _, name := range []string{
		"ETag", "X-Request-Id", "X-Correlation-Id", "X-Total-Count", "X-RateLimit-Limit", "Traceparent", "Link", "Location",
		"Server", "Content-Language", "X-Subject-Token", "X-Access-Token-abc123", "X-Token-s3cret",
	} {
		h.Set(name, "abc123")
	}

	got, others := summarizeResponseHeaders(h, nil, redactWords("s3cret"))

	if len(got) != named || others != len(h)-named {
		t.Errorf("%d headers named and %d counted, want %d and %d: %+v", len(got), others, named, len(h)-named, got)
	}
	for _, header := range got {
		if header.Value != masked || header.Hidden != hiddenNotAllowed || strings.Contains(header.Name, "abc123") {
			t.Errorf("header = %+v, want its name only", header)
		}
	}
}

func TestResponseCredentialHeadersStayMasked(t *testing.T) {
	// A list that shows a credential header by mistake doesn't win.
	responseValues["Set-Cookie"] = func(value string) (string, bool) { return value, true }
	t.Cleanup(func() { delete(responseValues, "Set-Cookie") })
	h := http.Header{
		"Set-Cookie": {"sid=abc123"}, "Set-Cookie2": {"sid=abc123"}, "Authorization": {"Bearer abc123"}, "Proxy-Authorization": {"Basic abc123"},
		"Www-Authenticate": {`Bearer realm="abc123"`}, "Proxy-Authenticate": {"abc123"}, "X-Api-Key": {"k"},
	}

	got, others := summarizeResponseHeaders(h, map[string]bool{"X-Api-Key": true}, redactWords("s3cret"))

	if len(got) != len(h) || others != 0 {
		t.Fatalf("headers = %+v and %d others, want all %d named", got, others, len(h))
	}
	for _, header := range got {
		if header.Value != masked || header.Hidden != hiddenCredential {
			t.Errorf("header = %+v, want a masked credential", header)
		}
	}
}

func TestResponseHeadersOfAConnectionWithAShortSecret(t *testing.T) {
	ds := newDS(t, "", map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": twoByteSecret})
	got, _ := summarizeResponseHeaders(http.Header{"Accept-Ranges": {"bytes"}}, nil, ds.bulkRedactor())
	if want := []headerSummary{{Name: withheldMessage, Value: withheldMessage}}; !reflect.DeepEqual(got, want) {
		t.Errorf("headers = %+v, want them withheld", got)
	}
}
