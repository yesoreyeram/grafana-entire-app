package plugin

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// maxExactFloatInt is the largest integer magnitude a float64 holds exactly (2^53).
const maxExactFloatInt = 1 << 53

// numberKind says how a cell of a number field was read.
type numberKind int

const (
	numberNone  numberKind = iota // null or not a number: a null cell
	numberInt                     // an integer that fits int64
	numberUint                    // an integer above math.MaxInt64 that fits uint64
	numberFloat                   // a fraction or exponent form, or a float64 from a hand-built document
	numberHuge                    // an integer outside the int64 and uint64 ranges
)

// number is one cell of a number field (HTTP-FR-13).
type number struct {
	kind numberKind
	i    int64
	u    uint64 // also set for non-negative numberInt values
	f    float64
}

// readNumber reads a JSON number or numeric text. Integers are kept exactly as
// int64 or uint64; everything else is a float64 as before.
func readNumber(v any) number {
	switch t := v.(type) {
	case json.Number:
		return parseNumberText(string(t))
	case string:
		return parseNumberText(strings.TrimSpace(t))
	case float64:
		return number{kind: numberFloat, f: t}
	}
	return number{}
}

func parseNumberText(s string) number {
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		n := number{kind: numberInt, i: i, f: float64(i)}
		if u, err := strconv.ParseUint(strings.TrimPrefix(s, "+"), 10, 64); err == nil {
			n.u = u
		}
		return n
	}
	if u, err := strconv.ParseUint(s, 10, 64); err == nil {
		return number{kind: numberUint, u: u, f: float64(u)}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return number{}
	}
	if isIntegerText(s) {
		return number{kind: numberHuge, f: f}
	}
	return number{kind: numberFloat, f: f}
}

// isIntegerText reports whether s is a plain decimal integer such as "-12".
func isIntegerText(s string) bool {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "-"), "+")
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// inexact reports whether the cell is an integer that a float64 would round.
func (n number) inexact() bool {
	switch n.kind {
	case numberInt:
		return n.i > maxExactFloatInt || n.i < -maxExactFloatInt
	case numberUint, numberHuge:
		return true
	}
	return false
}

// numberColumn builds a number field. Columns stay float64 as long as that is
// exact; a column whose integers need more than 53 bits becomes int64, or
// uint64 when its values are all non-negative and some exceed int64, so
// alerts, expressions and recorded queries get every digit. Browsers read
// frames as JavaScript numbers and show such values rounded, which an info
// notice says. When neither type holds every value exactly (fractions mixed
// with large integers, or integers beyond 64 bits) the column is float64 and a
// warning says how many values were rounded, so a wrong ID is never silent.
func numberColumn(fd manifest.Field, rows []any) (*data.Field, *data.Notice) {
	cells := make([]number, len(rows))
	for i, r := range rows {
		cells[i] = readNumber(manifest.EvalOne(fd.Path, r))
	}
	if !anyInexact(cells) {
		return data.NewField(fd.Name, nil, floatValues(cells)), nil
	}
	if fitsInt64(cells) {
		return data.NewField(fd.Name, nil, intValues(cells)), browserNotice(fd.Name, cells)
	}
	if fitsUint64(cells) {
		return data.NewField(fd.Name, nil, uintValues(cells)), browserNotice(fd.Name, cells)
	}
	return data.NewField(fd.Name, nil, floatValues(cells)), roundedNotice(fd.Name, cells)
}

func anyInexact(cells []number) bool {
	for _, c := range cells {
		if c.inexact() {
			return true
		}
	}
	return false
}

func fitsInt64(cells []number) bool {
	for _, c := range cells {
		if c.kind != numberNone && c.kind != numberInt {
			return false
		}
	}
	return true
}

func fitsUint64(cells []number) bool {
	for _, c := range cells {
		switch {
		case c.kind == numberNone, c.kind == numberUint:
		case c.kind == numberInt && c.i >= 0:
		default:
			return false
		}
	}
	return true
}

func floatValues(cells []number) []*float64 {
	out := make([]*float64, len(cells))
	for i, c := range cells {
		if c.kind != numberNone {
			f := c.f
			out[i] = &f
		}
	}
	return out
}

func intValues(cells []number) []*int64 {
	out := make([]*int64, len(cells))
	for i, c := range cells {
		if c.kind == numberInt {
			v := c.i
			out[i] = &v
		}
	}
	return out
}

func uintValues(cells []number) []*uint64 {
	out := make([]*uint64, len(cells))
	for i, c := range cells {
		switch c.kind {
		case numberInt, numberUint:
			v := c.u
			out[i] = &v
		}
	}
	return out
}

func roundedNotice(field string, cells []number) *data.Notice {
	n := countInexact(cells)
	return &data.Notice{
		Severity: data.NoticeSeverityWarning,
		Text: fmt.Sprintf("field %q: %d integer %s too large to hold exactly alongside the other values and %s rounded; declare the field as type string to keep %s exact",
			field, n, plural(n, "value is", "values are"), plural(n, "was", "were"), plural(n, "it", "them")),
	}
}

func browserNotice(field string, cells []number) *data.Notice {
	n := countInexact(cells)
	return &data.Notice{
		Severity: data.NoticeSeverityInfo,
		Text: fmt.Sprintf("field %q: %d integer %s above 2^53: exact in alerts and expressions, but panels show %s rounded; declare the field as type string to display every digit",
			field, n, plural(n, "value is", "values are"), plural(n, "it", "them")),
	}
}

func countInexact(cells []number) int {
	n := 0
	for _, c := range cells {
		if c.inexact() {
			n++
		}
	}
	return n
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// numberKindOf is the inferred type of a JSON number. Integers a float64
// can't hold exactly are almost always identifiers, so they are inferred as
// text: exact in panels too, where a number would be rounded (HTTP-FR-13).
func numberKindOf(n json.Number) string {
	if readNumber(n).inexact() {
		return "string"
	}
	return "number"
}
