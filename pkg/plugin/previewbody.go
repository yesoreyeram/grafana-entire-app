package plugin

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxPreviewedBytes is how much of a body is read to preview its start. Names
// late in an object decide how earlier members are shown, so it is far more
// than a preview quotes.
const maxPreviewedBytes = 1 << 20

// previewSite is where a body preview is shown, and previewChange what kept it
// from showing the body as it was sent; both label entire_preview_masked_total
// (SEC-INSP-08).
type (
	previewSite   string
	previewChange string
)

const (
	previewInspect previewSite = "inspect" // the response details
	previewError   previewSite = "error"   // the detail of a failed request

	previewKey         previewChange = "key"          // a credential-like name or value is masked
	previewInvalidJSON previewChange = "invalid_json" // it ends where the body stops being JSON
	previewLimit       previewChange = "limit"        // it ends where the body gets too large or deep to scan
)

// previewObserver counts the previews that hide part of a body.
type previewObserver interface {
	observePreviewMasked(site previewSite, change previewChange)
}

// bodyPreviewer quotes the start of upstream bodies for registry editors on
// the inspect route. Nobody else gets one.
type bodyPreviewer struct {
	redact  redactFunc
	numbers numberSecrets
	metrics previewObserver
}

// bodyPreviewer previews bodies without this connection's secrets.
func (d *Datasource) bodyPreviewer() bodyPreviewer {
	return bodyPreviewer{redact: d.bulkRedactor(), numbers: newNumberSecrets(d.credentials()), metrics: d.observer()}
}

// quote returns the start of a body, and why it ends early when that is not
// its length.
func (p bodyPreviewer) quote(b []byte, contentType string, maxChars int, site previewSite) (text string, stopped previewChange) {
	text, change := previewBody(b, contentType, maxChars, p.redact, p.numbers)
	if change != "" {
		p.metrics.observePreviewMasked(site, change)
	}
	if change != previewKey {
		stopped = change
	}
	return text, stopped
}

// previewBody quotes at most maxChars of a body, without the connection's
// secrets and without values under credential-like names (SEC-INSP-05). What
// the body holds decides how it is read, not its content type: an upstream can
// label JSON as anything. A quote that ends before the body does ends with an
// ellipsis.
//
// Secrets are cut out of the raw text first, so a secret that spans several
// JSON tokens is found; again in every decoded string, where it can be written
// with escapes; and once more in the result. JSON numbers that contain one of
// numbers are masked whole, however they are written (AUTH-NFR-08).
func previewBody(b []byte, contentType string, maxChars int, redact redactFunc, numbers numberSecrets) (string, previewChange) {
	raw, more := redactPrefix(b, maxPreviewedBytes, redact)
	if more && !numbers.empty() {
		// A number cut short no longer shows which secret it holds.
		raw = strings.TrimRight(raw, "0123456789+-.eE")
	}
	m := newBodyMasker(redact, numbers)
	text, stopped := raw, previewChange("")
	switch document := trimJSONPrefix(raw); {
	case looksLikeJSON(document), !numbers.empty() && isPrimitiveStream(document):
		values, err := scanJSON(document, 0)
		text = m.jsonValues(values, 0)
		switch {
		case more, errors.Is(err, errJSONTooDeep):
			stopped = previewLimit
		case err != nil:
			stopped = previewInvalidJSON
		}
	case mediaTypeOf(contentType) == "application/x-www-form-urlencoded", isParameterList(document):
		text = m.form(document, more)
	}
	text = redact(text)
	if quote, cut := cutRunes(text, maxChars); cut {
		text, stopped, more = quote, "", true
	}
	if more || stopped != "" {
		text += "…"
	}
	if stopped == "" && m.changed {
		return text, previewKey
	}
	return text, stopped
}

// form masks a form body. The last pair of a body that was cut is left out,
// since its name may be incomplete.
func (m *bodyMasker) form(body string, cut bool) string {
	if cut {
		body = body[:max(strings.LastIndexByte(body, '&'), 0)]
	}
	out, ok := m.parameters(body, 0, !cut)
	if !ok {
		return m.hide()
	}
	return out
}

// isParameterList reports whether a body is name=value pairs only, such as a
// token endpoint's answer that is labelled as text.
func isParameterList(s string) bool {
	return strings.Contains(s, "=") && !strings.ContainsFunc(s, func(r rune) bool { return r == '<' || unicode.IsSpace(r) })
}

// redactPrefix redacts the first limit bytes of a body and reports whether the
// body is longer. A secret cut at the end of what was read can sit in the last
// secretMarginBytes, so those are read but not returned.
func redactPrefix(b []byte, limit int, redact redactFunc) (string, bool) {
	more := len(b) > limit
	if more {
		b = b[:limit]
	}
	text := redact(strings.ToValidUTF8(string(b), ""))
	if more {
		text = strings.ToValidUTF8(text[:max(len(text)-secretMarginBytes, 0)], "")
	}
	return text, more
}

// cutRunes returns the first n runes of s and whether there were more.
func cutRunes(s string, n int) (string, bool) {
	if len(s) <= n || utf8.RuneCountInString(s) <= n {
		return s, false
	}
	for i := range s {
		if n == 0 {
			return s[:i], true
		}
		n--
	}
	return s, false
}
