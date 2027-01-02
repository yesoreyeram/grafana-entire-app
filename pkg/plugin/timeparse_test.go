package plugin

import (
	"math"
	"testing"
	"time"
)

func TestParseTime(t *testing.T) {
	at := func(s string) *time.Time {
		ts, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			t.Fatal(err)
		}
		ts = ts.UTC()
		return &ts
	}
	cases := map[string]struct {
		in   any
		want *time.Time
	}{
		"RFC 3339 UTC":                  {"2026-12-01T10:00:00Z", at("2026-12-01T10:00:00Z")},
		"RFC 3339 with offset":          {"2026-12-01T12:30:00+02:30", at("2026-12-01T10:00:00Z")},
		"RFC 3339 nanoseconds":          {"2026-12-01T10:00:00.123456789Z", at("2026-12-01T10:00:00.123456789Z")},
		"no offset is UTC":              {"2026-12-01T10:00:00", at("2026-12-01T10:00:00Z")},
		"space separator":               {"2026-12-01 10:00:00", at("2026-12-01T10:00:00Z")},
		"space separator with offset":   {"2026-12-01 11:00:00+01:00", at("2026-12-01T10:00:00Z")},
		"date only":                     {"2026-12-01", at("2026-12-01T00:00:00Z")},
		"surrounding spaces":            {"  2026-12-01T10:00:00Z ", at("2026-12-01T10:00:00Z")},
		"epoch seconds":                 {float64(1764583200), at("2025-12-01T10:00:00Z")},
		"fractional epoch seconds":      {1764583200.25, at("2025-12-01T10:00:00.25Z")},
		"epoch milliseconds":            {float64(1764583200123), at("2025-12-01T10:00:00.123Z")},
		"fractional epoch milliseconds": {1764583200123.5, at("2025-12-01T10:00:00.1235Z")},
		"epoch zero":                    {float64(0), at("1970-01-01T00:00:00Z")},
		"negative epoch seconds":        {float64(-86400), at("1969-12-31T00:00:00Z")},
		"epoch seconds as text":         {"1764583200", at("2025-12-01T10:00:00Z")},
		"epoch milliseconds as text":    {"1764583200123", at("2025-12-01T10:00:00.123Z")},
		"fractional epoch as text":      {"1764583200.5", at("2025-12-01T10:00:00.5Z")},
		"just below the ms threshold":   {99999999999.0, at("5138-11-16T09:46:39Z")},
		"at the ms threshold":           {1e11, at("1973-03-03T09:46:40Z")},
		"latest epoch":                  {float64(253402300799999), at("9999-12-31T23:59:59.999Z")},
		"epoch beyond year 9999":        {float64(253402300800000), nil},
		"epoch before year 1":           {-1e15, nil},
		"offset pushes before year 1":   {"0001-01-01T00:00:00+01:00", nil},
		"offset pushes past year 9999":  {"9999-12-31T23:00:00-05:00", nil},
		"NaN":                           {math.NaN(), nil},
		"infinity":                      {math.Inf(1), nil},
		"text infinity":                 {"Infinity", nil},
		"hex text":                      {"0x10", nil},
		"exponent text":                 {"1e9", nil},
		"empty text":                    {"", nil},
		"garbage text":                  {"yesterday", nil},
		"invalid date":                  {"2026-13-40", nil},
		"boolean":                       {true, nil},
		"null":                          {nil, nil},
		"object":                        {map[string]any{"t": 1.0}, nil},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := parseTime(c.in)
			switch {
			case c.want == nil && got != nil:
				t.Fatalf("parseTime(%v) = %v, want nil", c.in, got)
			case c.want != nil && got == nil:
				t.Fatalf("parseTime(%v) = nil, want %v", c.in, c.want)
			case c.want != nil && !got.Equal(*c.want):
				t.Fatalf("parseTime(%v) = %v, want %v", c.in, got.Format(time.RFC3339Nano), c.want.Format(time.RFC3339Nano))
			case got != nil && got.Location() != time.UTC:
				t.Fatalf("parseTime(%v) is in %v, want UTC", c.in, got.Location())
			}
		})
	}
}

// FuzzParseTime checks that any text or number parses without panicking and that
// every parsed time is in UTC and within years 1 to 9999.
func FuzzParseTime(f *testing.F) {
	for _, s := range []string{"2026-12-01T10:00:00Z", "1764583200", "1764583200123.5", "-1", "2026-12-01 10:00:00+01:00", ""} {
		f.Add(s, 0.0)
	}
	f.Add("", 1e11)
	f.Add("", -1e15)
	f.Fuzz(func(t *testing.T, s string, n float64) {
		for _, v := range []any{s, n} {
			ts := parseTime(v)
			if ts == nil {
				continue
			}
			if ts.Location() != time.UTC {
				t.Fatalf("parseTime(%v) is not UTC", v)
			}
			if y := ts.Year(); y < 1 || y > 9999 {
				t.Fatalf("parseTime(%v) year %d is out of range", v, y)
			}
		}
	})
}
