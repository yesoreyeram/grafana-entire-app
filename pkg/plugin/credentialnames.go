package plugin

import (
	"slices"
	"strings"
	"unicode"
)

// Redaction by value only knows the secrets Entire sent. A credential the
// upstream issued is recognised by the name it sits under (RFC 0014 §6.4,
// SEC-INSP-05). Names are compared normalised: lower case, without anything
// that isn't a letter or digit.

// credentialNameParts make a name credential-like wherever they occur in it.
var credentialNameParts = []string{
	"token", "secret", "password", "passwd", "apikey", "accesskey", "signingkey", "clientkey", "privatekey",
	"authorization", "cookie", "session", "credential", "signature", "jwt", "assertion", "saml", "csrf", "xsrf",
}

// credentialNames are credential-like only as the whole name.
var credentialNames = []string{"key", "sig", "bearer", "pwd", "pass", "otp", "auth", "ticket"}

// neutralNames contain a credential part but hold no credential.
var neutralNames = []string{"tokentype", "sessioncount"}

// counterSuffixes end the names of numbers that count or time credentials,
// such as max_tokens, rather than being one.
var counterSuffixes = []string{"tokens", "count", "limit", "length", "ttl", "expiresin", "expiresat"}

// shownCredentialNames are the only credential-like names a preview shows, in
// this spelling: an upstream can put an issued token in a name
// (access_token_<token>), or in the punctuation of one.
var shownCredentialNames = spellings(
	"access_token", "refresh_token", "id_token", "token", "api_key", "client_secret", "secret", "password",
	"passwd", "pwd", "session", "session_id", "session_token", "cookie", "authorization", "credential",
	"credentials", "signature", "sig", "jwt", "assertion", "otp", "csrf_token", "xsrf_token", "private_key",
	"access_key", "secret_key", "key", "bearer", "pass", "auth", "ticket", "code",
	// Counters, whose numbers stay readable.
	"tokens", "max_tokens", "total_tokens", "prompt_tokens", "completion_tokens", "input_tokens", "output_tokens",
	"token_count", "token_limit",
)

// shownCredentialHeaders are the credential headers a name/value pair's label
// may name.
var shownCredentialHeaders = spellings(
	"Authorization", "Proxy-Authorization", "WWW-Authenticate", "Proxy-Authenticate", "Cookie", "Set-Cookie", "Set-Cookie2",
)

// spellings maps each name's normalised form to the name.
func spellings(names ...string) map[string]string {
	out := make(map[string]string, len(names))
	for _, name := range names {
		out[normalizeName(name)] = name
	}
	return out
}

// normalizeName returns a name's lower-case letters and digits.
func normalizeName(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, name)
}

// isCredentialName reports whether a normalised name is credential-like.
func isCredentialName(normalized string) bool {
	if slices.Contains(neutralNames, normalized) {
		return false
	}
	return slices.Contains(credentialNames, normalized) ||
		slices.ContainsFunc(credentialNameParts, func(part string) bool { return strings.Contains(normalized, part) })
}

// isCounterName reports whether a normalised name says its number is a count,
// a limit or a lifetime.
func isCounterName(normalized string) bool {
	return slices.ContainsFunc(counterSuffixes, func(suffix string) bool { return strings.HasSuffix(normalized, suffix) })
}

// isOAuthSibling reports whether a normalised name next to a code parameter
// makes that code an OAuth authorization code.
func isOAuthSibling(normalized string) bool {
	return normalized == "state" || normalized == "redirecturi"
}

// shownName is how a preview names a credential-like key or parameter.
func shownName(normalized string) string {
	if name, ok := shownCredentialNames[normalized]; ok {
		return name
	}
	return masked
}

// credentialLabel reports whether the label of a name/value pair, such as
// {"name":"Authorization","value":"…"}, names a credential, and how a preview
// shows that label.
func credentialLabel(label string) (shown string, credential bool) {
	normalized := normalizeName(label)
	if header, ok := shownCredentialHeaders[normalized]; ok {
		return header, true
	}
	if !isCredentialName(normalized) {
		return "", false
	}
	return shownName(normalized), true
}
