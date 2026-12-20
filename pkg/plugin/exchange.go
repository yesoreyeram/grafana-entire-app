package plugin

import (
	"io"
	"net/http"
	"net/textproto"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// maxSummaryBodyChars is how much of a request or response body a summary quotes.
const maxSummaryBodyChars = 2048

// previewWindowBytes is how much of a body is redacted before a preview is cut
// to maxSummaryBodyChars: enough for that many runes of any width plus room
// for a secret, even a PEM key, that starts just before the cut.
const previewWindowBytes = maxSummaryBodyChars*utf8.UTFMax + 16<<10

// masked replaces a credential in summaries, logs and error messages.
const masked = "***"

// requestSummary is the request a query sent, as the manifest editor's Test tab
// and the query inspector show it (UI-FR-06). Every value is redacted.
type requestSummary struct {
	Method  string          `json:"method"`
	URL     string          `json:"url"`
	Headers []headerSummary `json:"headers"`
	Body    string          `json:"body,omitempty"`
}

type headerSummary struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// responseSummary is the upstream's answer: status (0 when no response
// arrived), time spent waiting for and reading it, and the body size. An
// inspected query (the Test tab) also gets the response headers and the start
// of the body, redacted (OBS-FR-05, UI-FR-13); dashboards, alerts and the
// query inspector don't, so their frames stay small.
type responseSummary struct {
	Status     int             `json:"status,omitempty"`
	DurationMs float64         `json:"durationMs"`
	Bytes      int             `json:"bytes"`
	Headers    []headerSummary `json:"headers,omitempty"`
	Body       string          `json:"body,omitempty"`
}

// exchange is one request sent upstream and what came back.
type exchange struct {
	request  requestSummary
	response responseSummary
}

// credentials says which parts of a request carry the connection's credentials,
// so summaries mask them by name and not only by value: a basic auth header is
// base64 and a short key slips past value redaction.
type credentials struct {
	headers    map[string]bool
	queryParam string
}

// credentialsOf lists where a manifest's auth puts credentials. The API key
// header is masked whatever the connection's auth type, since a manifest
// header can also be named like it.
func credentialsOf(m *manifest.Manifest) credentials {
	c := credentials{headers: map[string]bool{"Authorization": true, "Proxy-Authorization": true}}
	if m.Auth.APIKeyInQuery() {
		c.queryParam = apiKeyName(m)
	} else {
		c.headers[textproto.CanonicalMIMEHeaderKey(apiKeyName(m))] = true
	}
	return c
}

// summarizeRequest describes a built request without its secrets.
func summarizeRequest(req *http.Request, creds credentials, redact redactFunc) requestSummary {
	return requestSummary{
		Method:  req.Method,
		URL:     summaryURL(req.URL, creds.queryParam, redact),
		Headers: summaryHeaders(req.Header, creds.headers, redact),
		Body:    summaryBody(req, redact),
	}
}

// summaryURL is the request URL without user info, with the API key parameter
// masked and every other secret value redacted.
func summaryURL(u *url.URL, keyParam string, redact redactFunc) string {
	clean := *u
	clean.User = nil
	if keyParam != "" {
		q := clean.Query()
		if q.Has(keyParam) {
			q.Set(keyParam, masked)
			clean.RawQuery = q.Encode()
		}
	}
	return redact(clean.String())
}

// summaryHeaders lists headers sorted by name; credential headers are masked
// whole, the rest redacted by value.
func summaryHeaders(h http.Header, credential map[string]bool, redact redactFunc) []headerSummary {
	names := make([]string, 0, len(h))
	for name := range h {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]headerSummary, 0, len(names))
	for _, name := range names {
		value := masked
		if !credential[textproto.CanonicalMIMEHeaderKey(name)] {
			value = redact(strings.Join(h.Values(name), ", "))
		}
		out = append(out, headerSummary{Name: name, Value: value})
	}
	return out
}

// summaryBody quotes the start of the request body, redacted. It reads a copy
// through GetBody, so the body that is sent is untouched.
func summaryBody(req *http.Request, redact redactFunc) string {
	if req.GetBody == nil {
		return ""
	}
	body, err := req.GetBody()
	if err != nil {
		return ""
	}
	defer body.Close()
	b, err := io.ReadAll(io.LimitReader(body, previewWindowBytes+1))
	if err != nil {
		return ""
	}
	return preview(b, redact)
}

// preview quotes the start of a body. Secrets are redacted before the text is
// cut, so a secret that straddles the cut can't leave its first characters
// behind; a cut body ends with an ellipsis.
func preview(b []byte, redact redactFunc) string {
	cut := len(b) > previewWindowBytes
	if cut {
		b = b[:previewWindowBytes]
	}
	text := redact(strings.ToValidUTF8(string(b), ""))
	if r := []rune(text); len(r) > maxSummaryBodyChars {
		text, cut = string(r[:maxSummaryBodyChars]), true
	}
	if cut {
		text += "…"
	}
	return text
}

// responseCredentials are response headers that hand out credentials, masked
// whole like the request's credential headers.
var responseCredentials = map[string]bool{"Set-Cookie": true, "Set-Cookie2": true}

// inspect adds the response headers and the start of the body to a summary.
// Cookies the upstream sets and any credential header it echoes are masked
// whole; every other value is redacted.
func (s *responseSummary) inspect(res upstreamResponse, creds credentials, redact redactFunc) {
	if res.header == nil {
		return
	}
	hidden := make(map[string]bool, len(creds.headers)+len(responseCredentials))
	for name := range creds.headers {
		hidden[name] = true
	}
	for name := range responseCredentials {
		hidden[name] = true
	}
	s.Headers = summaryHeaders(res.header, hidden, redact)
	s.Body = preview(res.raw, redact)
}

// durationMs is a duration in milliseconds with microsecond precision.
func durationMs(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000
}

// origin is the definition a query ran: the manifest name, its published
// revision (0 for a draft) and whether the draft ran.
type origin struct {
	manifest string
	revision int
	draft    bool
}

// custom is the frame's custom metadata that traces a result back to the
// definition that produced it (AUD-FR-06). The revision is left out for a
// draft, which has none.
func (o origin) custom() map[string]any {
	c := map[string]any{"manifest": o.manifest, "draft": o.draft}
	if !o.draft && o.revision > 0 {
		c["revision"] = o.revision
	}
	return c
}

// meta is the frame metadata of a query: the redacted request for the query
// inspector and, under custom, its origin and the request and response
// summaries for the Test tab.
func (e exchange) meta(o origin) *data.FrameMeta {
	custom := o.custom()
	custom["request"] = e.request
	custom["response"] = e.response
	return &data.FrameMeta{
		ExecutedQueryString: e.request.Method + " " + e.request.URL,
		Custom:              custom,
	}
}
