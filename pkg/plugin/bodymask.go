package plugin

import (
	"net/url"
	"slices"
	"strings"

	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// maxMaskedStringBytes bounds the text a bodyMasker examines, over all levels
// of strings inside strings; what comes after it is masked unexamined.
const maxMaskedStringBytes = 8 * maxPreviewedBytes

// bodyMasker rewrites an upstream body so that no value under a
// credential-like name is left in it (RFC 0014 §6.4, SEC-INSP-05). It looks
// inside JSON strings, URLs and form bodies, and masks whole what looks like
// one of them but can't be read completely.
type bodyMasker struct {
	redact  redactFunc
	numbers numberSecrets
	// changed says that a rule, not just redaction, hid something.
	changed bool
	budget  int
}

func newBodyMasker(redact redactFunc, numbers numberSecrets) *bodyMasker {
	return &bodyMasker{redact: redact, numbers: numbers, budget: maxMaskedStringBytes}
}

// hide returns the text that stands in for a hidden value.
func (m *bodyMasker) hide() string {
	m.changed = true
	return masked
}

// jsonValues renders a JSON document or stream, one value per line; depth is
// how deep it is nested.
func (m *bodyMasker) jsonValues(values []*jsonNode, depth int) string {
	var b strings.Builder
	for i, v := range values {
		if i > 0 {
			b.WriteByte('\n')
		}
		m.write(&b, v, depth)
	}
	return b.String()
}

func (m *bodyMasker) write(b *strings.Builder, n *jsonNode, depth int) {
	switch n.kind {
	case nodeObject:
		m.writeObject(b, n, depth)
	case nodeArray:
		b.WriteByte('[')
		for i, item := range n.items {
			if i > 0 {
				b.WriteByte(',')
			}
			m.write(b, item, depth+1)
		}
		if !n.open {
			b.WriteByte(']')
		}
	case nodeString:
		writeJSONString(b, m.text(n.text, depth))
	case nodeRedacted:
		writeJSONString(b, masked)
	case nodeNumber:
		if m.numbers.inLiteral(n.text) {
			writeJSONString(b, masked)
			return
		}
		b.WriteString(n.text)
	default:
		b.WriteString(n.text)
	}
}

func (m *bodyMasker) writeObject(b *strings.Builder, n *jsonNode, depth int) {
	siblings := siblingsOf(n)
	b.WriteByte('{')
	for i, member := range n.members {
		if i > 0 {
			b.WriteByte(',')
		}
		normalized := normalizeName(member.key)
		credential := siblings.isCredential(normalized)
		writeJSONString(b, m.name(member.key, normalized, credential, depth))
		b.WriteByte(':')
		if isPairLabel(normalized) && member.value.kind == nodeString {
			if shown, ok := credentialLabel(member.value.text); ok {
				m.changed = true
				writeJSONString(b, shown)
				continue
			}
		}
		switch {
		case credential && member.value.kind == nodeNumber && isCounterName(normalized):
			m.write(b, member.value, depth+1)
		case credential, siblings.hidesPairValue(normalized, member.value):
			m.writeHidden(b, member.value)
		default:
			m.write(b, member.value, depth+1)
		}
	}
	if !n.open {
		b.WriteByte('}')
	}
}

// writeHidden masks a value whole, containers with their keys: a key below a
// credential can be one itself. Only true, false and null stay.
func (m *bodyMasker) writeHidden(b *strings.Builder, n *jsonNode) {
	if n.kind == nodeLiteral {
		b.WriteString(n.text)
		return
	}
	writeJSONString(b, m.hide())
}

// name is how a key is shown: a credential-like one only in a fixed spelling,
// any other like the text of a value.
func (m *bodyMasker) name(name, normalized string, credential bool, depth int) string {
	if !credential {
		return m.text(name, depth)
	}
	shown := shownName(normalized)
	if shown != name {
		m.changed = true
	}
	return shown
}

func writeJSONString(b *strings.Builder, s string) {
	b.WriteByte('"')
	b.WriteString(manifest.EscapeJSONString(s))
	b.WriteByte('"')
}

// siblings is what the other members of an object say about a member that has
// a neutral name of its own.
type siblings struct {
	oauth   bool // a code here is an OAuth authorization code
	pair    bool // a name or key member says value holds a credential
	unknown bool // the object broke off before a label that could say so
}

func siblingsOf(n *jsonNode) siblings {
	// The part that is missing could have held the state or the label.
	s := siblings{oauth: n.open, unknown: n.open}
	for _, member := range n.members {
		normalized := normalizeName(member.key)
		s.oauth = s.oauth || isOAuthSibling(normalized)
		if isPairLabel(normalized) && member.value.kind == nodeString {
			_, credential := credentialLabel(member.value.text)
			s.pair = s.pair || credential
			s.unknown = false
		}
	}
	return s
}

func (s siblings) isCredential(normalized string) bool {
	return isCredentialName(normalized) || (s.oauth && normalized == "code")
}

// hidesPairValue reports whether a member is the value of a credential
// name/value pair. When the label is missing only a plain value is hidden: a
// container such as the data of a long list is still masked by its own names.
func (s siblings) hidesPairValue(normalized string, value *jsonNode) bool {
	if normalized != "value" && normalized != "val" && normalized != "data" {
		return false
	}
	return s.pair || (s.unknown && value.kind != nodeObject && value.kind != nodeArray)
}

func isPairLabel(normalized string) bool { return normalized == "name" || normalized == "key" }

// text masks a decoded string: JSON inside it, the credentials of a URL and
// the parameters of a query string. A string that looks like one of them but
// can't be read completely is masked whole.
func (m *bodyMasker) text(s string, depth int) string {
	s = m.redact(s)
	m.budget -= len(s)
	document := trimJSONPrefix(s)
	isJSON := looksLikeJSON(document)
	if !isJSON && !mayBeReference(s) {
		return s
	}
	if depth >= maxJSONDepth || m.budget < 0 {
		return m.hide()
	}
	if isJSON {
		values, err := scanJSON(document, depth+1)
		if err != nil {
			return m.hide()
		}
		return m.jsonValues(values, depth+1)
	}
	out, ok := m.reference(s, depth+1)
	if !ok {
		return m.hide()
	}
	return out
}

// mayBeReference reports whether s could be a URL, absolute or relative, or a
// list of parameters.
func mayBeReference(s string) bool {
	return strings.Contains(s, "://") || strings.ContainsAny(s, "?#%=")
}

// reference masks a URL's user info and its credential-named query and
// fragment parameters, or those of a bare parameter list. It reports false
// when some part of s can't be read.
func (m *bodyMasker) reference(s string, depth int) (string, bool) {
	if !strings.ContainsAny(s, "/?#") {
		return m.parameters(s, depth, true)
	}
	u, err := url.Parse(s)
	// Path parameters (;jsessionid=…) and encoded data in a path have no names
	// to go by, and an opaque URL can hold user info.
	if err != nil || strings.ContainsAny(u.Path, `;=%{"`) || strings.ContainsAny(u.Opaque, `;=%{"@`) {
		return "", false
	}
	query, queryOK := m.parameters(u.RawQuery, depth, true)
	fragment, fragmentOK := m.parameters(u.EscapedFragment(), depth, true)
	if !queryOK || !fragmentOK {
		return "", false
	}
	if u.User == nil && query == u.RawQuery && fragment == u.EscapedFragment() {
		return s, true
	}
	if u.User != nil {
		m.changed = true
	}
	// Assembled by hand: url.URL would escape the *** of a masked value.
	clean := *u
	clean.User, clean.RawQuery, clean.Fragment, clean.RawFragment = nil, "", "", ""
	out := clean.String()
	if query != "" {
		out += "?" + query
	}
	if fragment != "" {
		out += "#" + fragment
	}
	return out, true
}

// parameters masks name=value pairs joined by &: a query string, a fragment or
// a form body. Untouched pairs stay as they were written. complete says no
// pair is missing. It reports false when a pair can't be decoded.
func (m *bodyMasker) parameters(raw string, depth int, complete bool) (string, bool) {
	if raw == "" {
		return "", true
	}
	if strings.Contains(raw, ";") {
		return "", false // net/url refuses it: some servers split pairs there
	}
	type parameter struct{ raw, name, value string }
	pairs := strings.Split(raw, "&")
	params := make([]parameter, 0, len(pairs))
	for _, pair := range pairs {
		name, value, _ := strings.Cut(pair, "=")
		name, nameErr := url.QueryUnescape(name)
		value, valueErr := url.QueryUnescape(value)
		if nameErr != nil || valueErr != nil {
			return "", false
		}
		params = append(params, parameter{pair, name, value})
	}
	others := siblings{oauth: !complete || slices.ContainsFunc(params, func(p parameter) bool { return isOAuthSibling(normalizeName(p.name)) })}
	for i, p := range params {
		normalized := normalizeName(p.name)
		if others.isCredential(normalized) {
			pairs[i] = shownName(normalized) + "=" + m.hide()
			continue
		}
		// A name without a value can hold anything a value can.
		name, value := m.text(p.name, depth), m.text(p.value, depth)
		if name != p.name || value != p.value {
			pairs[i] = escapeParameter(name) + "=" + escapeParameter(value)
		}
	}
	return strings.Join(pairs, "&"), true
}

// escapeParameter escapes a parameter's name or value but keeps *** readable.
func escapeParameter(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "%2A", "*")
}

// jsonPrefixes stop a browser from running a JSON answer as a script. The
// longer spellings come first.
var jsonPrefixes = []string{")]}',", ")]}'", "while(1);", "for(;;);"}

// trimJSONPrefix drops a byte order mark and one of jsonPrefixes from the
// start of a body.
func trimJSONPrefix(s string) string {
	s = strings.TrimSpace(strings.TrimPrefix(s, "\uFEFF"))
	for _, prefix := range jsonPrefixes {
		if rest, ok := strings.CutPrefix(s, prefix); ok {
			return strings.TrimSpace(rest)
		}
	}
	return s
}
