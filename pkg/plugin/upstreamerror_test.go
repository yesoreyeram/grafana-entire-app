package plugin

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
)

// issued is a token the upstream made up: redaction doesn't know it.
const issued = "abc123"

const healthManifest = `{"name":"demo","health":{"path":"/"},"queries":[{"id":"q","request":{"path":"/"}}]}`

// answer builds what doJSON read from an upstream.
func answer(status int, contentType, body string) upstreamResponse {
	header := http.Header{}
	if contentType != "" {
		header.Set("Content-Type", contentType)
	}
	return upstreamResponse{status: status, bytes: len(body), header: header, raw: []byte(body)}
}

func TestSummarizeErrorBody(t *testing.T) {
	const jsonType = "application/json"
	tests := []struct {
		name        string
		contentType string
		body        string
		want        string
	}{
		{"free text only", jsonType, `{"message":"abc123"}`, "(application/json, 20 bytes) (message hidden)"},
		{"unknown identifier", jsonType, `{"error":"abc123"}`, "(application/json, 18 bytes, details hidden)"},
		{"known identifier", jsonType, `{"error":"invalid_grant"}`, "(application/json, 25 bytes) invalid_grant"},
		{"known identifier in capitals", jsonType, `{"error":"Invalid_Grant"}`, "(application/json, 25 bytes) invalid_grant"},
		{"identifier with a token behind it", jsonType, `{"error":"invalid_grant abc123"}`, "(application/json, 32 bytes, details hidden)"},
		{"code when error is unknown", jsonType, `{"error":"abc123","code":"not_found"}`, "(application/json, 37 bytes) not_found"},
		{"status and description", jsonType, `{"error":"rate_limited","status":429,"error_description":"abc123"}`, "(application/json, 66 bytes) rate_limited, status 429 (message hidden)"},
		{"status out of range", jsonType, `{"status":600123}`, "(application/json, 17 bytes, details hidden)"},
		{"status as text", jsonType, `{"status":"429"}`, "(application/json, 16 bytes, details hidden)"},
		{"fractional status", jsonType, `{"status":429.5}`, "(application/json, 16 bytes, details hidden)"},
		{"container values", jsonType, `{"error":{"code":"abc123"},"message":["abc123"]}`, "(application/json, 48 bytes) (message hidden)"},
		{"null message", jsonType, `{"message":null}`, "(application/json, 16 bytes, details hidden)"},
		{"JSON array", jsonType, `["abc123"]`, "(application/json, 10 bytes, details hidden)"},
		{"truncated JSON", jsonType, `{"error":"invalid_grant","x":"abc`, "(application/json, 33 bytes, details hidden)"},
		{"byte order mark", "text/plain", "\uFEFF{\"error\":\"invalid_token\"}", "(text/plain, 28 bytes) invalid_token"},
		{"XML wrapped in JSON", jsonType, `{"detail":"<SessionToken>abc123</SessionToken>"}`, "(application/json, 48 bytes) (message hidden)"},
		{"XML", "application/xml", `<SessionToken>abc123</SessionToken>`, "(application/xml, 35 bytes, details hidden)"},
		{"HTML", "text/html; charset=UTF-8", `<p>abc123</p>`, "(text/html; charset=utf-8, 13 bytes, details hidden)"},
		{"token as charset", "text/html; charset=abc123", `<p>`, "(text/html, 3 bytes, details hidden)"},
		{"no content type", "", `abc123`, "(no content type, 6 bytes, details hidden)"},
		{"blank body", jsonType, " \n", "(empty body)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := summarizeErrorBody(answer(http.StatusBadRequest, tt.contentType, tt.body))
			if want := "upstream returned HTTP 400 " + tt.want; got != want {
				t.Errorf("summary = %q, want %q", got, want)
			}
			if strings.Contains(got, issued) {
				t.Errorf("summary %q quotes the upstream", got)
			}
		})
	}
}

func TestSafeMediaType(t *testing.T) {
	for in, want := range map[string]string{
		"application/json":                           "application/json",
		"Application/JSON; charset=UTF-8":            "application/json; charset=utf-8",
		"text/plain; access_token=abc123":            "text/plain",
		"text/plain; charset=abc123":                 "text/plain",
		"text/plain; charset=utf-8; charset=abc123":  "text/plain",
		"application/abc123+json":                    "application/*+json",
		"image/abc123+xml; charset=utf-8":            "application/*+xml; charset=utf-8",
		"application/abc123":                         "other",
		"abc123":                                     "other",
		"text/html;;abc123":                          "text/html",
		" ":                                          "no content type",
		"application/problem+json; profile=\"abc123": "application/problem+json",
	} {
		if got := safeMediaType(in); got != want {
			t.Errorf("safeMediaType(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestClassifyFailure(t *testing.T) {
	policy := netguard.Load(func(string) string { return "" })
	// http.Client wraps every failure, with the URL it was calling.
	wrap := func(err error) error {
		return &url.Error{Op: "Get", URL: "https://other.example.com/?access_token=" + issued, Err: err}
	}
	tests := []struct {
		err  error
		want failureClass
	}{
		{policy.CheckIP("other.example.com", netip.MustParseAddr("127.0.0.1")), failHostPolicy},
		{errTooManyRedirects, failTooManyRedirects},
		{errCredentialRedirect, failRedirectRefused},
		{errSecretInRedirect, failRedirectRefused},
		{errSecretInReplayedBody, failRedirectRefused},
		{fmt.Errorf("%w: the limit is 1 MiB", errResponseTooLarge), failTooLarge},
		{httpclient.ErrResponseBodyTooLarge, failTooLarge},
		{context.DeadlineExceeded, failTimeout},
		{&net.DNSError{Err: "no such host", Name: "x", IsNotFound: true}, failDNS},
		{&net.DNSError{Err: "i/o timeout", Name: "x", IsTimeout: true}, failTimeout},
		{x509.UnknownAuthorityError{}, failTLS},
		{http.ErrSchemeMismatch, failTLS},
		{&net.OpError{Op: "remote error", Err: errors.New("tls: bad certificate")}, failTLS},
		{&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, failConnectionRefused},
		{&net.OpError{Op: "read", Err: syscall.ECONNRESET}, failTransport},
		{errors.New("timeout: tls connection refused by abc123"), failTransport}, // text never picks the class
	}
	for _, tt := range tests {
		if tt.err == nil {
			t.Fatalf("no error to classify as %q", tt.want)
		}
		err := wrap(tt.err)
		if got := classifyFailure(err); got != tt.want {
			t.Errorf("classifyFailure(%v) = %q, want %q", tt.err, got, tt.want)
		}
		failure := transportFailure(err, 1<<20)
		if msg := failure.Error(); !strings.HasPrefix(msg, "upstream request failed: "+string(tt.want)) || strings.Contains(msg, issued) || strings.Contains(msg, "example.com") {
			t.Errorf("message = %q, want only the class %q", msg, tt.want)
		}
		if !errors.Is(failure, err) {
			t.Errorf("the failure lost its cause %v", tt.err)
		}
	}
}

// SEC-INSP-10: nothing the upstream sent, in a body, a header or a redirect,
// reaches a query's error or Save & test, for any user.
func TestErrorsQuoteNoUpstreamText(t *testing.T) {
	refused := httptest.NewServer(http.NotFoundHandler())
	refused.Close() // its port now refuses connections
	respond := func(status int, contentType, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	redirect := func(location string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusFound)
		}
	}
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{"session in a JSON error", respond(401, "application/json", `{"session":"abc123"}`), "upstream returned HTTP 401 (application/json, 20 bytes, details hidden)"},
		{"known identifier", respond(400, "application/json", `{"error":"invalid_grant","status":429,"message":"abc123"}`), "upstream returned HTTP 400 (application/json, 57 bytes) invalid_grant, status 429 (message hidden)"},
		{"HTML error", respond(500, "text/html; charset=abc123", `<b>abc123</b>`), "upstream returned HTTP 500 (text/html, 13 bytes, details hidden)"},
		{"text instead of JSON", respond(200, "text/plain", `abc123`), "upstream returned HTTP 200 with text/plain that isn't valid JSON (details hidden)"},
		{"broken JSON", respond(200, "application/json", `{"a":abc123}`), "upstream returned HTTP 200 with application/json that isn't valid JSON (details hidden)"},
		{"redirect with the connection's key", redirect(refused.URL + "/?next=abc123&key=key-s3cret"), "upstream request failed: redirect refused"},
		{"redirect to a dead host", redirect(refused.URL + "/?access_token=abc123"), "upstream request failed: connection refused"},
		{"redirect the policy refuses", redirect("http://169.254.169.254/abc123"), hostPolicyRefusal},
		{"malformed redirect", redirect("https://%zz/?access_token=abc123"), "upstream request failed: transport error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()
			ds := newDS(t, srv.URL, map[string]any{}, map[string]string{"apiKey": "key-s3cret"})
			ds.source = staticSource{mustManifest(t, healthManifest)}

			res := run(t, ds, `{"queryId":"q"}`)
			if res.Error == nil || res.Error.Error() != tt.want {
				t.Errorf("query error = %v, want %q", res.Error, tt.want)
			}
			raw, err := res.Frames[0].MarshalJSON()
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), issued) {
				t.Errorf("frame quotes the upstream: %s", raw)
			}
			health, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
			if err != nil || health.Status != backend.HealthStatusError || health.Message != tt.want {
				t.Errorf("health = %+v, %v; want %q", health, err, tt.want)
			}
		})
	}
}

func TestUntrustedCertificateIsATLSFailure(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	res := run(t, newDS(t, srv.URL, map[string]any{}, nil), `{"queryId":"raw"}`)
	if res.Error == nil || res.Error.Error() != "upstream request failed: tls" {
		t.Fatalf("error = %v, want a tls failure", res.Error)
	}
}

// summaryShape is every summary an error answer can have: fixed words,
// numbers and listed identifiers.
var summaryShape = regexp.MustCompile(`^upstream returned HTTP 500 \((empty body|(` +
	`no content type|other|(application/\*\+(json|xml)|` + alternatives(knownMediaTypes) + `)(; charset=(` + alternatives(knownCharsets) + `))?` +
	`), \d+ bytes(, details hidden)?)\)( (` + alternatives(knownErrorCodes) + `))?(,? status [1-5]\d\d)?( \(message hidden\))?$`)

func alternatives(words []string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = regexp.QuoteMeta(w)
	}
	return strings.Join(quoted, "|")
}

func FuzzSummarizeErrorBody(f *testing.F) {
	f.Add(`{"error":"invalid_grant","status":429,"message":"x"}`, "application/json; charset=utf-8")
	f.Add(`{"error":"x","code":"NOT_FOUND"}`, "application/x+json")
	f.Add("<b>x</b>", "text/html; charset=x")
	f.Add("", "")
	f.Fuzz(func(t *testing.T, body, contentType string) {
		if got := summarizeErrorBody(answer(http.StatusInternalServerError, contentType, body)); !summaryShape.MatchString(got) {
			t.Fatalf("summary of %q (%q) is not made of fixed parts: %q", body, contentType, got)
		}
	})
}
