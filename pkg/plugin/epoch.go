package plugin

import (
	"encoding/json"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
)

// maxEpochDigits bounds the text of an epoch value read exactly: nanoseconds
// in year 9999 need 20 digits, so longer text is noise, and a bound keeps a
// hostile response from making the parser do unbounded big-number work.
const maxEpochDigits = 40

// nanosPerUnit are the epoch units a time field can declare (HTTP-FR-11).
var nanosPerUnit = map[string]int64{
	"s":  int64(time.Second),
	"ms": int64(time.Millisecond),
	"us": int64(time.Microsecond),
	"ns": int64(time.Nanosecond),
}

var (
	// minEpochSeconds and maxEpochSeconds bound epoch values to years 1 to 9999.
	minEpochSeconds = big.NewInt(time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC).Unix())
	maxEpochSeconds = big.NewInt(time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC).Unix())

	nanosPerSecond = big.NewInt(int64(time.Second))
)

// parseTimeIn reads a time field value. With a declared unit, the value is a
// number of that unit since the epoch, given as a JSON number or numeric
// string, and nothing is detected: text such as RFC 3339 is a null cell.
// Without one, the format is detected (parseTime, HTTP-FR-09).
func parseTimeIn(v any, unit string) *time.Time {
	if unit == "" {
		return parseTime(v)
	}
	perUnit, ok := nanosPerUnit[unit]
	if !ok {
		return nil
	}
	ts, ok := fromEpochIn(epochRat(v), perUnit)
	if !ok {
		return nil
	}
	return &ts
}

// epochRat reads a JSON number, float or numeric string exactly, so a
// nanosecond epoch keeps every digit that float64 would round away. It is
// nil for anything that is not a finite number.
func epochRat(v any) *big.Rat {
	switch t := v.(type) {
	case json.Number:
		return decimalRat(string(t))
	case float64:
		return floatRat(t)
	case string:
		s := strings.TrimSpace(t)
		if !epochString.MatchString(s) {
			return nil
		}
		return decimalRat(s)
	}
	return nil
}

// decimalRat parses decimal text exactly. Text with an exponent goes through
// float64, since big.Rat would expand any exponent it is given.
func decimalRat(s string) *big.Rat {
	if strings.ContainsAny(s, "eE") {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil
		}
		return floatRat(f)
	}
	if len(s) > maxEpochDigits {
		return nil
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil
	}
	return r
}

func floatRat(f float64) *big.Rat {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return new(big.Rat).SetFloat64(f)
}

// fromEpochIn converts an epoch count of units of perUnit nanoseconds, rounded
// to the nearest nanosecond, to a UTC time within years 1 to 9999.
func fromEpochIn(count *big.Rat, perUnit int64) (time.Time, bool) {
	if count == nil {
		return time.Time{}, false
	}
	nanos := roundRat(new(big.Rat).Mul(count, new(big.Rat).SetInt64(perUnit)))
	sec, nsec := new(big.Int).DivMod(nanos, nanosPerSecond, new(big.Int))
	if sec.Cmp(minEpochSeconds) < 0 || sec.Cmp(maxEpochSeconds) > 0 {
		return time.Time{}, false
	}
	return time.Unix(sec.Int64(), nsec.Int64()).UTC(), true
}

// roundRat rounds to the nearest integer, halves away from zero.
func roundRat(r *big.Rat) *big.Int {
	q, m := new(big.Int).QuoRem(r.Num(), r.Denom(), new(big.Int))
	twice := new(big.Int).Abs(m)
	twice.Lsh(twice, 1)
	if twice.Cmp(r.Denom()) >= 0 {
		q.Add(q, big.NewInt(int64(r.Num().Sign())))
	}
	return q
}
