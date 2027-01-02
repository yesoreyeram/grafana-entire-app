package plugin

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
)

// A failed upstream request is described twice (RFC 0014 §6.4, SEC-INSP-10):
//
//   - the summary, for everyone who can query the connection, quotes no
//     upstream text. Redaction only knows the secrets Entire sent, so a token
//     the upstream issued, in a body or in a Location URL, would pass it.
//   - the detail, only for the POST inspect route, says what the upstream sent.

// upstreamError is a failed upstream request. Its message is the summary, so
// code that prints or wraps the error never leaks the detail by accident.
type upstreamError struct {
	summary string
	detail  error // what happened, quoting the upstream; callers redact it
	// unmasked says the detail is Go's own error text, which can hold a URL
	// the upstream chose; a quoted body is masked already.
	unmasked bool
}

func (e *upstreamError) Error() string { return e.summary }

// Unwrap keeps the cause's type, which decides the error's status and source.
func (e *upstreamError) Unwrap() error { return e.detail }

// upstreamDetail words err for a registry editor on the inspect route.
func upstreamDetail(err error, bodies bodyPreviewer) string {
	var failed *upstreamError
	switch {
	case !errors.As(err, &failed):
		return err.Error()
	case failed.unmasked:
		return maskErrorText(failed.detail.Error(), newBodyMasker(bodies.redact, bodies.numbers))
	default:
		return failed.detail.Error()
	}
}

// maskErrorText masks the credentials of the URLs in an error message, word by
// word: Go quotes a URL it failed on, such as a redirect's, in its error text.
func maskErrorText(message string, m *bodyMasker) string {
	words := strings.Split(message, " ")
	for i, word := range words {
		if core := strings.Trim(word, `"':,()`); core != "" {
			before, after, _ := strings.Cut(word, core)
			words[i] = before + m.text(core, 0) + after
		}
	}
	return strings.Join(words, " ")
}

// failureClass says why no usable answer arrived. It is picked from the
// error's type, never from its text.
type failureClass string

const (
	failTimeout           failureClass = "timeout"
	failConnectionRefused failureClass = "connection refused"
	failDNS               failureClass = "dns"
	failTLS               failureClass = "tls"
	failRedirectRefused   failureClass = "redirect refused"
	failTooManyRedirects  failureClass = "too many redirects"
	failHostPolicy        failureClass = "host policy"
	failTooLarge          failureClass = "response too large"
	failTransport         failureClass = "transport error" // everything else
)

// classifyFailure picks the class of an error from sending a request or
// reading its response.
func classifyFailure(err error) failureClass {
	var dnsErr *net.DNSError
	switch {
	case netguard.IsBlocked(err):
		return failHostPolicy
	case errors.Is(err, errTooManyRedirects):
		return failTooManyRedirects
	case errors.Is(err, errRedirectRefused):
		return failRedirectRefused
	case errors.Is(err, errResponseTooLarge), errors.Is(err, httpclient.ErrResponseBodyTooLarge):
		return failTooLarge
	case isTimeout(err):
		return failTimeout
	case errors.As(err, &dnsErr):
		return failDNS
	case isTLSFailure(err):
		return failTLS
	case errors.Is(err, syscall.ECONNREFUSED):
		return failConnectionRefused
	default:
		return failTransport
	}
}

// isTLSFailure reports whether err comes from the TLS handshake: a refused
// certificate, a server that doesn't speak TLS, or an alert from either side.
func isTLSFailure(err error) bool {
	var (
		certErr    *tls.CertificateVerificationError
		recordErr  tls.RecordHeaderError
		unknownErr x509.UnknownAuthorityError
		hostErr    x509.HostnameError
		invalidErr x509.CertificateInvalidError
		opErr      *net.OpError
	)
	switch {
	case errors.Is(err, http.ErrSchemeMismatch),
		errors.As(err, &certErr), errors.As(err, &recordErr),
		errors.As(err, &unknownErr), errors.As(err, &hostErr), errors.As(err, &invalidErr):
		return true
	case errors.As(err, &opErr):
		// crypto/tls reports alerts as a net.OpError with one of these fixed
		// operations; the alert's own type is unexported.
		return opErr.Op == "remote error" || opErr.Op == "local error"
	default:
		return false
	}
}

// hostPolicyHint is the same for every refusal: which host and rule it was can
// come from an upstream's redirect, so only the log names them.
const hostPolicyHint = " (plain http and internal addresses are refused by default; the plugin's log names the host and the rule)"

// transportFailure describes a request that got no answer, or one whose body
// could not be read. limit is the connection's response limit.
func transportFailure(err error, limit int64) error {
	class := classifyFailure(err)
	summary := "upstream request failed: " + string(class)
	switch {
	case class == failHostPolicy:
		summary += hostPolicyHint
	case errors.Is(err, errResponseTooLarge):
		summary += " (the limit is " + formatBytes(limit) + ")"
	}
	return &upstreamError{summary: summary, detail: err, unmasked: true}
}

// statusFailure describes an answer outside 2xx.
func statusFailure(res upstreamResponse, detail error) error {
	return &upstreamError{summary: summarizeErrorBody(res), detail: detail}
}

// notJSONFailure describes a 2xx answer whose body isn't valid JSON.
func notJSONFailure(res upstreamResponse, detail error) error {
	return &upstreamError{
		summary: fmt.Sprintf("upstream returned HTTP %d with %s that isn't valid JSON (details hidden)",
			res.status, safeMediaType(res.header.Get("Content-Type"))),
		detail: detail,
	}
}

// knownErrorCodes are the only error identifiers a summary repeats: the codes
// of RFC 6749 §5.2 and RFC 6750 §3.1, and common API ones. Any other value
// could be, or carry, a credential.
var knownErrorCodes = []string{
	"invalid_request", "invalid_client", "invalid_grant", "unauthorized_client",
	"unsupported_grant_type", "invalid_scope", "invalid_token", "insufficient_scope",
	"bad_request", "unauthorized", "forbidden", "not_found", "conflict",
	"rate_limited", "too_many_requests", "timeout", "unavailable", "internal_error",
}

// freeTextFields are the conventional fields of a JSON error body that hold
// prose. A summary only says that there is one.
var freeTextFields = []string{"message", "detail", "title", "error_description"}

// summarizeErrorBody describes an error answer by its status, media type and
// size, and by the parts of a JSON body that come from fixed vocabularies.
func summarizeErrorBody(res upstreamResponse) string {
	prefix := fmt.Sprintf("upstream returned HTTP %d", res.status)
	if len(bytes.TrimSpace(res.raw)) == 0 {
		return prefix + " (empty body)"
	}
	about := fmt.Sprintf("%s, %d bytes", safeMediaType(res.header.Get("Content-Type")), res.bytes)
	known, hasText := conventionalFields(res.raw)
	if len(known) == 0 && !hasText {
		return fmt.Sprintf("%s (%s, details hidden)", prefix, about)
	}
	out := fmt.Sprintf("%s (%s)", prefix, about)
	if len(known) > 0 {
		out += " " + strings.Join(known, ", ")
	}
	if hasText {
		out += " (message hidden)"
	}
	return out
}

// conventionalFields reads the top-level fields of a JSON error body: the
// known identifier and status it holds, and whether it has a free-text field.
func conventionalFields(b []byte) (known []string, hasText bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimPrefix(b, []byte("\uFEFF")), &fields); err != nil {
		return nil, false
	}
	for _, key := range []string{"error", "code"} {
		if code, ok := knownErrorCode(fields[key]); ok {
			known = append(known, code)
			break
		}
	}
	if status, err := strconv.Atoi(string(fields["status"])); err == nil && status >= 100 && status <= 599 {
		known = append(known, "status "+strconv.Itoa(status))
	}
	hasText = slices.ContainsFunc(freeTextFields, func(key string) bool {
		value, ok := fields[key]
		return ok && string(value) != "null"
	})
	return known, hasText
}

// knownErrorCode returns the listed spelling of a JSON string that is one of
// knownErrorCodes in any letter case.
func knownErrorCode(raw json.RawMessage) (string, bool) {
	var value string
	if len(raw) == 0 || json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	i := slices.IndexFunc(knownErrorCodes, func(code string) bool { return strings.EqualFold(code, value) })
	if i < 0 {
		return "", false
	}
	return knownErrorCodes[i], true
}

// Media types and charsets a summary may name. A header can carry anything,
// so only these spellings are ever shown.
var (
	knownMediaTypes = []string{
		"application/json", "application/problem+json", "application/x-ndjson",
		"application/xml", "application/problem+xml", "text/xml", "text/html", "text/plain", "text/csv",
		"application/x-www-form-urlencoded", "application/octet-stream", "application/pdf",
	}
	knownCharsets = []string{
		"utf-8", "us-ascii", "iso-8859-1", "utf-16", "utf-16le", "utf-16be", "windows-1252",
	}
)

// safeMediaType names a Content-Type from fixed lists: a known media type
// with its known charset, the family of another JSON or XML type, or "other".
func safeMediaType(contentType string) string {
	if strings.TrimSpace(contentType) == "" {
		return "no content type"
	}
	essence := mediaTypeOf(contentType)
	switch {
	case slices.Contains(knownMediaTypes, essence):
	case strings.HasSuffix(essence, "+json"):
		essence = "application/*+json"
	case strings.HasSuffix(essence, "+xml"):
		essence = "application/*+xml"
	default:
		return "other"
	}
	_, params, err := mime.ParseMediaType(contentType)
	if charset := strings.ToLower(params["charset"]); err == nil && slices.Contains(knownCharsets, charset) {
		return essence + "; charset=" + charset
	}
	return essence
}
