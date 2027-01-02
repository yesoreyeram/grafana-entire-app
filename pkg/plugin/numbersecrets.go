package plugin

import (
	"encoding/json"
	"math"
	"math/bits"
	"slices"
	"strconv"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// withheldNumberNotice tells the user why some numbers of a frame are null
// (AUTH-NFR-08).
const withheldNumberNotice = "Some numbers were withheld because they contain a secret of this connection " +
	"that is made only of digits; use a secret with other characters to see them."

const (
	// maxPlainDigits bounds the plain form of a number written with an
	// exponent. It covers the whole float64 range; a longer one is withheld
	// instead of written out.
	maxPlainDigits = 1100
	// maxPlainLiteral is the length up to which a literal without an exponent
	// has no other spelling: a float64 holds 15 digits exactly.
	maxPlainLiteral = 15
)

// numberSecrets finds the secrets made only of digits in numbers, which text
// redaction doesn't see: an upstream can echo one as a number, inside a longer
// number or written another way, such as 1e21 (RFC 0008 §6.5).
type numberSecrets struct {
	digits []string // the digit-only secrets
	// values are the secrets with leading zeros as a number shows them: 007123
	// read as a number is 7123.
	values []string
}

func newNumberSecrets(secrets []string) numberSecrets {
	var s numberSecrets
	for _, v := range secrets {
		if v == "" || !allDigits(v) {
			continue
		}
		s.digits = append(s.digits, v)
		if v[0] == '0' {
			s.values = append(s.values, trimLeadingZeros(v))
		}
	}
	return s
}

func (s numberSecrets) empty() bool { return len(s.digits) == 0 }

// inLiteral reports whether a number, as it was written, equals or contains a
// secret: in its own digits, in its exact plain decimal form, or in the plain
// form of the float64 it is read as, which can round into one.
func (s numberSecrets) inLiteral(literal string) bool {
	if s.empty() {
		return false
	}
	if containsDigits(literal, s.digits) {
		return true
	}
	plain, ok := plainDecimal(literal)
	if !ok {
		return false // not a number
	}
	if plain == "" || s.inPlain(plain) {
		return true
	}
	if len(literal) <= maxPlainLiteral && !strings.ContainsAny(literal, "eE") {
		return false
	}
	f, err := strconv.ParseFloat(literal, 64)
	return err == nil && s.inPlain(strconv.FormatFloat(f, 'f', -1, 64))
}

// inFloat reports whether a float of the given size (32 or 64 bits) equals or
// contains a secret in its shortest or its exact plain decimal form.
func (s numberSecrets) inFloat(f float64, bitSize int) bool {
	if s.empty() || math.IsNaN(f) || math.IsInf(f, 0) {
		return false
	}
	return s.inPlain(strconv.FormatFloat(f, 'f', -1, bitSize)) || s.inPlain(exactDecimal(f))
}

// containsDigits reports whether a number's text contains any of the secrets.
func containsDigits(text string, secrets []string) bool {
	return slices.ContainsFunc(secrets, func(secret string) bool { return strings.Contains(text, secret) })
}

// inPlain checks a decimal without an exponent.
func (s numberSecrets) inPlain(plain string) bool {
	if containsDigits(plain, s.digits) {
		return true
	}
	if len(s.values) == 0 {
		return false
	}
	whole, fraction, _ := strings.Cut(trimSign(plain), ".")
	return strings.Trim(fraction, "0") == "" && slices.Contains(s.values, trimLeadingZeros(whole))
}

func trimLeadingZeros(digits string) string {
	if trimmed := strings.TrimLeft(digits, "0"); trimmed != "" {
		return trimmed
	}
	return "0"
}

// plainDecimal writes a decimal number without an exponent. ok is false when
// the text isn't one; the result is empty when it would be longer than
// maxPlainDigits because of its exponent.
func plainDecimal(literal string) (plain string, ok bool) {
	mantissa, exponent, hasExponent := cutExponent(trimSign(literal))
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits := whole + fraction
	if digits == "" || !allDigits(digits) {
		return "", false
	}
	if !hasExponent {
		return mantissa, true
	}
	if unsigned := trimSign(exponent); unsigned == "" || !allDigits(unsigned) {
		return "", false
	}
	shift, err := strconv.Atoi(exponent)
	if err != nil || shift > maxPlainDigits || shift < -maxPlainDigits {
		return "", true // err: the exponent itself is out of range
	}
	point := len(whole) + shift
	if max(point, len(digits), len(digits)-point) > maxPlainDigits {
		return "", true
	}
	switch {
	case point <= 0:
		return "0." + strings.Repeat("0", -point) + digits, true
	case point >= len(digits):
		return digits + strings.Repeat("0", point-len(digits)), true
	default:
		return digits[:point] + "." + digits[point:], true
	}
}

func cutExponent(s string) (mantissa, exponent string, found bool) {
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		return s[:i], s[i+1:], true
	}
	return s, "", false
}

// trimSign drops one leading sign.
func trimSign(s string) string {
	if s != "" && (s[0] == '+' || s[0] == '-') {
		return s[1:]
	}
	return s
}

func allDigits(s string) bool { return strings.Trim(s, "0123456789") == "" }

// exactDecimal writes the exact value of a finite float64: every digit, where
// the shortest form stops at the first ones that identify it.
func exactDecimal(f float64) string {
	const mantissaBits, exponentBias = 52, 1023
	raw := math.Float64bits(f)
	exponent := int(raw>>mantissaBits) & 0x7ff
	mantissa := raw & (1<<mantissaBits - 1)
	if exponent == 0 {
		exponent = 1 // subnormal
	} else {
		mantissa |= 1 << mantissaBits
	}
	if mantissa == 0 {
		return "0"
	}
	// f is an integer divided by 2^k, which has k digits after the point.
	k := exponentBias + mantissaBits - exponent - bits.TrailingZeros64(mantissa)
	return strconv.FormatFloat(f, 'f', max(k, 0), 64)
}

// numberGuard withholds the numbers of one query's result that contain a
// secret and remembers that it did, for the frame's notice. A nil guard
// withholds nothing.
type numberGuard struct {
	secrets  numberSecrets
	withheld bool
}

func (g *numberGuard) active() bool { return g != nil && !g.secrets.empty() }

// hidesLiteral reports whether a number as the upstream wrote it must be
// withheld.
func (g *numberGuard) hidesLiteral(literal string) bool {
	return g.active() && g.note(g.secrets.inLiteral(literal))
}

func (g *numberGuard) note(hide bool) bool {
	g.withheld = g.withheld || hide
	return hide
}

// values withholds the numbers in the values of a column, before they are
// converted and lose digits. Numbers inside objects and arrays become null
// too; text counts as a number only in a column that reads it as one.
func (g *numberGuard) values(fd manifest.Field, values []any) {
	if !g.active() {
		return
	}
	readsText := fd.Type == "number" || fd.Type == "time"
	for i, v := range values {
		if text, ok := v.(string); ok && readsText {
			if g.hidesNumericText(text) {
				values[i] = nil
			}
			continue
		}
		values[i] = g.value(v)
	}
}

func (g *numberGuard) hidesNumericText(text string) bool {
	text = strings.TrimSpace(text)
	_, numeric := plainDecimal(text)
	return numeric && g.hidesLiteral(text)
}

// value returns a decoded JSON value without the numbers that must be
// withheld. Containers are changed in place.
func (g *numberGuard) value(v any) any {
	switch t := v.(type) {
	case json.Number:
		if g.hidesLiteral(string(t)) {
			return nil
		}
	case map[string]any:
		for k, item := range t {
			t[k] = g.value(item)
		}
	case []any:
		for i, item := range t {
			t[i] = g.value(item)
		}
	}
	return v
}

// field returns a number field with the cells that must be withheld set to
// null. A field that can't hold null is replaced by one that can.
func (g *numberGuard) field(f *data.Field) *data.Field {
	if !g.active() || !f.Type().Numeric() {
		return f
	}
	null := data.NewFieldFromFieldType(f.Type().NullableType(), 1).At(0)
	out := f
	for i := range f.Len() {
		v, ok := f.ConcreteAt(i)
		if !ok || !g.note(g.hidesNumber(v)) {
			continue
		}
		if !out.Nullable() {
			out = nullableField(f)
		}
		out.Set(i, null)
	}
	return out
}

// hidesNumber checks one cell of a number field.
func (g *numberGuard) hidesNumber(v any) bool {
	switch n := v.(type) {
	case float64:
		return g.secrets.inFloat(n, 64)
	case float32:
		return g.secrets.inFloat(float64(n), 32)
	case int64:
		return g.secrets.inLiteral(strconv.FormatInt(n, 10))
	case int32:
		return g.secrets.inLiteral(strconv.FormatInt(int64(n), 10))
	case int16:
		return g.secrets.inLiteral(strconv.FormatInt(int64(n), 10))
	case int8:
		return g.secrets.inLiteral(strconv.FormatInt(int64(n), 10))
	case uint64:
		return g.secrets.inLiteral(strconv.FormatUint(n, 10))
	case uint32:
		return g.secrets.inLiteral(strconv.FormatUint(uint64(n), 10))
	case uint16:
		return g.secrets.inLiteral(strconv.FormatUint(uint64(n), 10))
	case uint8:
		return g.secrets.inLiteral(strconv.FormatUint(uint64(n), 10))
	default:
		return true // a number type this check doesn't know can't be shown safe
	}
}

// nullableField copies a field into its nullable type.
func nullableField(f *data.Field) *data.Field {
	out := data.NewFieldFromFieldType(f.Type().NullableType(), f.Len())
	out.Name, out.Labels, out.Config = f.Name, f.Labels, f.Config
	for i := range f.Len() {
		out.SetConcrete(i, f.At(i))
	}
	return out
}
