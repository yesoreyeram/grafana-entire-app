package manifest

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Validation messages quote and print values the way JavaScript does, so the
// TypeScript validator in src/shared/manifest.ts can word every error exactly
// the same (MAN-NFR-02): strings as JSON.stringify quotes them and numbers as
// String(number) prints them.

// quote returns s as JSON.stringify(s) does: escaped quotes, backslashes and
// control characters; every other character as is.
func quote(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// formatNumber prints f as String(f) does in JavaScript: plain decimals from
// 1e-6 up to 1e21, exponent notation outside that range.
func formatNumber(f float64) string {
	abs := math.Abs(f)
	if abs == 0 || (abs >= 1e-6 && abs < 1e21) {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	s := strconv.FormatFloat(f, 'e', -1, 64) // e.g. 1.5e-07, 1e+21
	mantissa, exp, _ := strings.Cut(s, "e")
	sign, digits := exp[:1], strings.TrimLeft(exp[1:], "0")
	return mantissa + "e" + sign + digits
}

// formatValue prints a decoded JSON scalar as String(value) does.
func formatValue(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return formatNumber(t)
	default:
		return fmt.Sprint(t)
	}
}

// isBlank reports whether s is empty or only JSON whitespace (space, tab, CR
// and LF), as isBlank in src/shared/manifest.ts does. Unicode spaces count as
// text in both, so the two validators can't disagree on them.
func isBlank(s string) bool {
	return strings.Trim(s, " \t\r\n") == ""
}
