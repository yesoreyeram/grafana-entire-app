package plugin

import (
	"encoding/base64"
	"strings"
	"unicode/utf8"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// minRedactableLen is the shortest secret that redaction can replace by
// value: shorter ones match inside ordinary words, so replacing them would
// garble every message without making it safe (AUTH-NFR-06).
const minRedactableLen = 3

// withheldMessage replaces text that may contain a secret too short to
// redact. It carries no value from the text it replaces.
const withheldMessage = "details withheld: this connection has a secret shorter than 3 characters, " +
	"which can't be hidden reliably; use a longer secret to see them"

// shortSecretWarning is added to a passing Save & test of a connection that
// holds a secret too short to redact.
const shortSecretWarning = "Warning: a secret of this connection is shorter than 3 characters, so error " +
	"details and request summaries are withheld; use a longer secret."

// secrets lists this connection's credential values: API key, token, password,
// TLS client key and secret connection fields.
func (d *Datasource) secrets() []string {
	if d.settings == nil {
		return nil
	}
	out := []string{d.settings.APIKey, d.settings.Token, d.settings.Password, d.settings.TLSClientKey}
	for _, v := range d.settings.SecretConfig {
		out = append(out, v)
	}
	return out
}

// sentCredentials lists the forms in which the plugin sends a secret that
// don't contain the secret verbatim. Basic auth sends
// base64(username:password); the Bearer token and the API key (header or
// query) are sent as they are, so the secrets themselves match them. The
// Basic credential is also listed without its padding, which decodes to the
// same username and password.
func (d *Datasource) sentCredentials() []string {
	if d.settings == nil || d.settings.Password == "" {
		return nil
	}
	basic := basicCredential(d.settings.Username, d.settings.Password)
	return []string{basic, strings.TrimRight(basic, "=")}
}

// credentials lists everything that must not leave the connection: its
// secrets and the forms the plugin sends them in.
func (d *Datasource) credentials() []string {
	return append(d.secrets(), d.sentCredentials()...)
}

// basicCredential is the value of a Basic Authorization header after "Basic ".
func basicCredential(username, password string) string {
	return base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
}

// hasShortSecret reports whether the connection holds a non-empty secret that
// is too short to redact by value.
func (d *Datasource) hasShortSecret() bool {
	for _, v := range d.secrets() {
		if v != "" && len(v) < minRedactableLen {
			return true
		}
	}
	return false
}

// redact hides secrets from the query inspector, logs, spans and error
// messages, which can echo the request or the upstream's response
// (AUTH-NFR-01). When a secret is too short to find reliably, the whole text
// is withheld instead (AUTH-NFR-06); callers keep their own value-free
// context, such as the error class.
func (d *Datasource) redact(s string) string {
	if s == "" {
		return s
	}
	if d.hasShortSecret() {
		return withheldMessage
	}
	return newSecretMatcher(d.credentials()).mask(s)
}

// bulkRedactor returns redact for text that is redacted in many pieces, such
// as every string of a body: it prepares the search for the secrets once.
func (d *Datasource) bulkRedactor() redactFunc {
	if d.hasShortSecret() {
		return d.redact
	}
	return newSecretMatcher(d.credentials()).mask
}

// secretMarginBytes bounds the longest spelling of a secret redaction must find
// whole when a body is redacted in a window rather than in full: room for a
// 16 KiB credential, such as a large PEM key, with every byte percent-encoded.
const secretMarginBytes = 3 * 16 << 10

// redactThenCut quotes the start of b in at most maxChars runes, redacting
// before it cuts, so a secret that straddles the cut can't leave its first
// characters behind (AUTH-NFR-01). It reports whether the quote is shorter
// than the text. more says b is itself only the start of a longer body.
//
// Only a window of b is redacted, so a large body costs little. When the
// window ends before the body does, a secret cut at its end can sit in the
// last secretMarginBytes runes of the redacted text, so those are never
// quoted; the window doubles until enough runes precede them, which also
// covers bodies that shrink when many secrets in them become ***.
func redactThenCut(b []byte, more bool, maxChars int, redact redactFunc) (string, bool) {
	window := maxChars*utf8.UTFMax + secretMarginBytes
	for {
		whole := window >= len(b)
		if whole {
			window = len(b)
		}
		runes := []rune(redact(strings.ToValidUTF8(string(b[:window]), "")))
		if whole && !more {
			if len(runes) > maxChars {
				return string(runes[:maxChars]), true
			}
			return string(runes), false
		}
		safe := max(len(runes)-secretMarginBytes, 0)
		if safe >= maxChars || whole {
			return string(runes[:min(safe, maxChars)]), true
		}
		window *= 2
	}
}

// warnShortSecret adds shortSecretWarning to a passing health check, so the
// user learns why later errors carry no details.
func (d *Datasource) warnShortSecret(res *backend.CheckHealthResult) {
	if res != nil && res.Status == backend.HealthStatusOk && d.hasShortSecret() {
		res.Message += " " + shortSecretWarning
	}
}
