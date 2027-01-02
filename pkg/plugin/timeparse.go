package plugin

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// epochMillisThreshold separates epoch seconds from epoch milliseconds: numbers
// whose absolute value is below it are seconds. 1e11 seconds is the year 5138;
// 1e11 milliseconds is March 1973, so both readings stay unambiguous in practice.
const epochMillisThreshold = 1e11

var (
	// minEpochMillis and maxEpochMillis bound epoch values to years 1 to 9999.
	minEpochMillis = float64(time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli())
	maxEpochMillis = float64(time.Date(9999, 12, 31, 23, 59, 59, 999e6, time.UTC).UnixMilli())

	// epochString matches a plain decimal number such as "1700000000" or "1700000000.5".
	epochString = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

	// timeLayouts are the text formats a time field accepts, tried in order. Fractional
	// seconds are optional in each; layouts without an offset are read as UTC.
	timeLayouts = []string{
		time.RFC3339Nano,
		"2006-01-02T15:04:05.999999999",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02",
	}
)

// parseTime reads a time field value (HTTP-FR-09): RFC 3339 text with any offset,
// or epoch seconds or milliseconds as a JSON number or numeric string. Results are
// in UTC; anything else, including times outside years 1 to 9999, is nil (a null cell).
func parseTime(v any) *time.Time {
	var (
		ts time.Time
		ok bool
	)
	switch t := v.(type) {
	case json.Number:
		if f, err := t.Float64(); err == nil {
			ts, ok = fromEpoch(f)
		}
	case float64:
		ts, ok = fromEpoch(t)
	case string:
		ts, ok = parseTimeString(t)
	}
	if !ok || ts.Year() < 1 || ts.Year() > 9999 {
		return nil
	}
	return &ts
}

func parseTimeString(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if epochString.MatchString(s) {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return time.Time{}, false
		}
		return fromEpoch(f)
	}
	for _, layout := range timeLayouts {
		if ts, err := time.Parse(layout, s); err == nil {
			return ts.UTC(), true
		}
	}
	return time.Time{}, false
}

// fromEpoch converts epoch seconds or milliseconds, keeping sub-millisecond precision
// as far as float64 allows.
func fromEpoch(f float64) (time.Time, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return time.Time{}, false
	}
	ms := f
	if math.Abs(f) < epochMillisThreshold {
		ms = f * 1000
	}
	if ms < minEpochMillis || ms > maxEpochMillis {
		return time.Time{}, false
	}
	whole := math.Floor(ms)
	nanos := time.Duration(math.Round((ms - whole) * float64(time.Millisecond)))
	return time.UnixMilli(int64(whole)).Add(nanos).UTC(), true
}
