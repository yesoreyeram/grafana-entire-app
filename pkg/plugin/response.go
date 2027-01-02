package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

// maxResponseBytes caps how much of a registry response is read; connections
// use their own, possibly lower, limit (HTTP-NFR-02).
const maxResponseBytes int64 = models.MaxResponseLimitMiB << 20

// maxErrorBodyChars is how much of a failed response's body the detail of an
// error quotes (HTTP-FR-05).
const maxErrorBodyChars = 200

// errResponseTooLarge marks a response that exceeds maxResponseBytes.
var errResponseTooLarge = errors.New("response is too large")

// upstreamResponse is what doJSON read: the decoded body, the status code (0
// when no response arrived), the body size in bytes, and the headers and raw
// body for the Test tab's response details (OBS-FR-05). raw is nil when the
// body could not be read whole.
type upstreamResponse struct {
	body   any
	status int
	bytes  int
	header http.Header
	raw    []byte
}

// doJSON sends the request, unless its Authorization header has no recorded
// source (AUTH-BIND-12), and decodes a JSON response of at most limit bytes.
// An empty body decodes to nil. The status and size are set whenever a
// response arrived, also when it is an error. Errors are upstreamErrors: their
// message quotes no upstream text (SEC-INSP-10), and their detail quotes the
// body as quote allows.
func doJSON(client *http.Client, req *http.Request, limit int64, quote bodyQuoter) (upstreamResponse, error) {
	if err := checkAuthorization(req); err != nil {
		return upstreamResponse{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return upstreamResponse{}, transportFailure(withoutRedirectURL(err), limit)
	}
	defer resp.Body.Close()
	out := upstreamResponse{status: resp.StatusCode, header: resp.Header}
	b, err := readBody(resp.Body, limit)
	if err != nil {
		return out, transportFailure(fmt.Errorf("%s returned %d: %w", req.URL.Host, resp.StatusCode, err), limit)
	}
	out.bytes, out.raw = len(b), b
	contentType := resp.Header.Get("Content-Type")
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return out, statusFailure(out, fmt.Errorf("%s returned %d: %s", req.URL.Host, resp.StatusCode, quote(b, contentType)))
	}
	if out.body, err = decodeJSON(b, contentType, quote); err != nil {
		return out, notJSONFailure(out, fmt.Errorf("%s returned %d: %w", req.URL.Host, resp.StatusCode, err))
	}
	return out, nil
}

// readBody reads at most limit bytes. A longer body is an error rather than a
// silently truncated document that would later fail as invalid JSON.
func readBody(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("could not read the response: %w", err)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%w: the limit is %s", errResponseTooLarge, formatBytes(limit))
	}
	return b, nil
}

// decodeJSON parses a response body (HTTP-FR-04). Bodies are parsed whatever
// their declared content type, since many APIs label JSON as text/plain; only
// when parsing fails does the error say what the upstream sent instead, as
// quote allows.
func decodeJSON(b []byte, contentType string, quote bodyQuoter) (any, error) {
	b = bytes.TrimPrefix(b, []byte("\uFEFF"))
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, nil
	}
	out, err := unmarshalKeepingNumbers(b)
	if err == nil {
		return out, nil
	}
	if !isJSONMediaType(mediaTypeOf(contentType)) {
		return nil, fmt.Errorf("expected a JSON response but got %s: %s", safeMediaType(contentType), quote(b, contentType))
	}
	return nil, fmt.Errorf("the %s response is not valid JSON: %w", safeMediaType(contentType), err)
}

// errTrailingData marks a body with more after its first JSON value.
var errTrailingData = errors.New("invalid data after the top-level value")

// unmarshalKeepingNumbers decodes one JSON document with numbers as
// json.Number, so integers above 2^53 keep every digit (HTTP-FR-13). Like
// json.Unmarshal, anything after the first value is an error.
func unmarshalKeepingNumbers(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, errors.New("unexpected end of JSON input")
		}
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errTrailingData
	}
	return out, nil
}

// mediaTypeOf returns the lower-case media type of a Content-Type header without parameters.
func mediaTypeOf(contentType string) string {
	if mt, _, err := mime.ParseMediaType(contentType); err == nil {
		return mt
	}
	mt, _, _ := strings.Cut(contentType, ";")
	return strings.ToLower(strings.TrimSpace(mt))
}

// isJSONMediaType reports whether a media type declares JSON: application/json,
// text/json or a +json suffix such as application/problem+json.
func isJSONMediaType(mt string) bool {
	return mt == "application/json" || mt == "text/json" || strings.HasSuffix(mt, "+json")
}

// bodyQuoter quotes the start of a response body for an error's detail.
type bodyQuoter func(b []byte, contentType string) string

// hideBody quotes nothing: only the inspect route may show what an upstream
// sent.
func hideBody([]byte, string) string { return "(body hidden)" }

// errorSnippet is the bodyQuoter of the inspect route.
func (p bodyPreviewer) errorSnippet(b []byte, contentType string) string {
	text, _ := p.quote(bytes.TrimSpace(b), contentType, maxErrorBodyChars, previewError)
	if text == "" {
		return "(empty body)"
	}
	return text
}

func formatBytes(n int64) string {
	if n >= 1<<20 && n%(1<<20) == 0 {
		return fmt.Sprintf("%d MiB", n>>20)
	}
	if n >= 1<<10 && n%(1<<10) == 0 {
		return fmt.Sprintf("%d KiB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}
