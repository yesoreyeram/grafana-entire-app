package plugin

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// secretMatcher finds secrets in a text however a request, or an upstream's
// echo of it, spells them (AUTH-SEC-03).
type secretMatcher []secretPattern

// secretPattern is one secret. Each of its characters can appear as it is or
// escaped for a JSON string, and each byte of either can be percent-encoded.
type secretPattern struct {
	raw   string
	chars []secretChar
	// starts are the bytes that any spelling of the secret can start with.
	starts [256]bool
}

// secretChar is one character of a secret; json is empty when a JSON string
// writes it as it is.
type secretChar struct{ raw, json string }

// newSecretMatcher matches the given secrets. Empty ones are ignored.
func newSecretMatcher(secrets []string) secretMatcher {
	values := slices.DeleteFunc(slices.Clone(secrets), func(v string) bool { return v == "" })
	slices.Sort(values)
	values = slices.Compact(values)
	m := make(secretMatcher, 0, len(values))
	for _, v := range values {
		m = append(m, newSecretPattern(v))
	}
	return m
}

func newSecretPattern(secret string) secretPattern {
	p := secretPattern{raw: secret, chars: make([]secretChar, 0, len(secret))}
	for rest := secret; rest != ""; {
		_, size := utf8.DecodeRuneInString(rest)
		p.chars = append(p.chars, secretChar{raw: rest[:size], json: jsonSpelling(rest[:size])})
		rest = rest[size:]
	}
	first := p.chars[0]
	p.starts[first.raw[0]] = true
	p.starts['%'] = true
	if first.json != "" {
		p.starts['\\'] = true
	}
	if first.raw == " " {
		p.starts['+'] = true
	}
	return p
}

// jsonSpelling returns how a JSON string escapes one character, or "" when it
// doesn't need to. Some encoders escape the slash too.
func jsonSpelling(char string) string {
	if char == "/" {
		return `\/`
	}
	if len(char) == 1 && (isDigit(char[0]) || isLetter(char[0])) {
		return ""
	}
	if escaped := manifest.EscapeJSONString(char); escaped != char {
		return escaped
	}
	return ""
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

func isLetter(c byte) bool { return 'a' <= c|0x20 && c|0x20 <= 'z' }

// span is the byte range [start, end) of one secret in a text.
type span struct{ start, end int }

// contains reports whether s contains any of the secrets.
func (m secretMatcher) contains(s string) bool {
	escaped := mayBeEscaped(s)
	for i := range m {
		if _, found := m[i].find(s, 0, escaped); found {
			return true
		}
	}
	return false
}

// mask replaces every occurrence of the secrets with ***. All of them are
// found in the original text before any is replaced, and overlapping ones
// become one ***, so replacing a secret can't hide another that contains or
// overlaps it and leave the rest of that one readable (AUTH-NFR-09).
func (m secretMatcher) mask(s string) string {
	spans := m.spans(s)
	if len(spans) == 0 {
		return s
	}
	var b strings.Builder
	end := 0
	for _, sp := range mergeOverlapping(spans) {
		b.WriteString(s[end:sp.start])
		b.WriteString(masked)
		end = sp.end
	}
	b.WriteString(s[end:])
	return b.String()
}

// spans lists every occurrence of the secrets in s, including those that
// overlap an earlier occurrence of the same secret.
func (m secretMatcher) spans(s string) []span {
	escaped := mayBeEscaped(s)
	var spans []span
	for i := range m {
		for from := 0; ; {
			sp, found := m[i].find(s, from, escaped)
			if !found {
				break
			}
			spans = append(spans, sp)
			from = sp.start + 1
		}
	}
	return spans
}

// mayBeEscaped reports whether s can spell a secret in another way than as it
// is. Most text can't, which makes searching it much cheaper.
func mayBeEscaped(s string) bool { return strings.ContainsAny(s, `%+\`) }

// find returns the first occurrence of the secret at or after from.
func (p *secretPattern) find(s string, from int, escaped bool) (span, bool) {
	if !escaped {
		i := strings.Index(s[from:], p.raw)
		return span{from + i, from + i + len(p.raw)}, i >= 0
	}
	for start := from; start < len(s); start++ {
		if !p.starts[s[start]] {
			continue
		}
		if end, ok := p.match(s, start); ok {
			return span{start, end}, true
		}
	}
	return span{}, false
}

// match returns the end of the longest spelling of the secret that starts at
// start. A % in a secret can be read as itself or as the start of an escape,
// so it follows every reading at once.
func (p *secretPattern) match(s string, start int) (end int, ok bool) {
	var a, b [2 * maxURLDecodes]int
	ends, next := append(a[:0], start), b[:0]
	for _, char := range p.chars {
		next = next[:0]
		for _, from := range ends {
			next = appendSpellingEnds(next, s, from, char.raw)
			if char.json != "" {
				next = appendSpellingEnds(next, s, from, char.json)
			}
		}
		if len(next) == 0 {
			return 0, false
		}
		ends, next = next, ends
	}
	return slices.Max(ends), true
}

// appendSpellingEnds appends where text can end that starts at from and has
// each of its bytes as it is or percent-encoded.
func appendSpellingEnds(ends []int, s string, from int, text string) []int {
	if text == "" {
		if slices.Contains(ends, from) {
			return ends
		}
		return append(ends, from)
	}
	if from >= len(s) {
		return ends
	}
	if s[from] == text[0] || (text[0] == ' ' && s[from] == '+') {
		ends = appendSpellingEnds(ends, s, from+1, text[1:])
	}
	if s[from] != '%' {
		return ends
	}
	// A URL inside a URL has the % of its escapes encoded again: %2F, %252F.
	for hex := from + 1; hex <= from+1+2*(maxURLDecodes-1) && hex+2 <= len(s); hex += 2 {
		c, ok := hexByte(s[hex], s[hex+1])
		if !ok {
			break
		}
		if c == text[0] || (text[0] == ' ' && c == '+') {
			ends = appendSpellingEnds(ends, s, hex+2, text[1:])
		}
		if c != '%' {
			break
		}
	}
	return ends
}

// hexByte reads the two hex digits of a percent-encoded byte.
func hexByte(high, low byte) (byte, bool) {
	h, okHigh := hexDigit(high)
	l, okLow := hexDigit(low)
	return h<<4 | l, okHigh && okLow
}

func hexDigit(c byte) (byte, bool) {
	switch lower := c | 0x20; {
	case isDigit(c):
		return c - '0', true
	case 'a' <= lower && lower <= 'f':
		return lower - 'a' + 10, true
	default:
		return 0, false
	}
}

// mergeOverlapping joins the spans that share at least one byte and returns
// them in text order. Spans that only touch stay separate.
func mergeOverlapping(spans []span) []span {
	slices.SortFunc(spans, func(a, b span) int { return a.start - b.start })
	merged := spans[:1]
	for _, sp := range spans[1:] {
		last := &merged[len(merged)-1]
		if sp.start < last.end {
			last.end = max(last.end, sp.end)
			continue
		}
		merged = append(merged, sp)
	}
	return merged
}
