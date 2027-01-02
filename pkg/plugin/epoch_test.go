package plugin

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

func TestParseTimeIn(t *testing.T) {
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
		unit string
		want *time.Time
	}{
		"no unit detects RFC 3339":         {"2026-12-01T10:00:00Z", "", at("2026-12-01T10:00:00Z")},
		"no unit detects milliseconds":     {json.Number("1764583200123"), "", at("2025-12-01T10:00:00.123Z")},
		"seconds":                          {json.Number("1764583200"), "s", at("2025-12-01T10:00:00Z")},
		"small seconds are not ms":         {json.Number("1000"), "s", at("1970-01-01T00:16:40Z")},
		"fractional seconds":               {json.Number("1764583200.25"), "s", at("2025-12-01T10:00:00.25Z")},
		"seconds as float":                 {1764583200.5, "s", at("2025-12-01T10:00:00.5Z")},
		"seconds as text":                  {" 1764583200 ", "s", at("2025-12-01T10:00:00Z")},
		"seconds with exponent":            {json.Number("1.7645832e9"), "s", at("2025-12-01T10:00:00Z")},
		"milliseconds":                     {json.Number("1764583200123"), "ms", at("2025-12-01T10:00:00.123Z")},
		"large ms are not detected as s":   {json.Number("99999999999"), "ms", at("1973-03-03T09:46:39.999Z")},
		"small milliseconds":               {json.Number("1000"), "ms", at("1970-01-01T00:00:01Z")},
		"microseconds":                     {json.Number("1764583200123456"), "us", at("2025-12-01T10:00:00.123456Z")},
		"nanoseconds keep every digit":     {json.Number("1764583200123456789"), "ns", at("2025-12-01T10:00:00.123456789Z")},
		"nanoseconds as text":              {"1764583200123456789", "ns", at("2025-12-01T10:00:00.123456789Z")},
		"fraction rounds to nanoseconds":   {json.Number("1764583200123.4567896"), "ms", at("2025-12-01T10:00:00.12345679Z")},
		"negative fraction rounds away":    {json.Number("-0.0000000005"), "s", at("1969-12-31T23:59:59.999999999Z")},
		"negative seconds":                 {json.Number("-86400"), "s", at("1969-12-31T00:00:00Z")},
		"latest second":                    {json.Number("253402300799.999999999"), "s", at("9999-12-31T23:59:59.999999999Z")},
		"beyond year 9999":                 {json.Number("253402300800"), "s", nil},
		"before year 1":                    {json.Number("-62135596801"), "s", nil},
		"text is not detected with a unit": {"2026-12-01T10:00:00Z", "s", nil},
		"exponent text is not a number":    {"1e9", "s", nil},
		"overlong digits":                  {json.Number(strings.Repeat("1", maxEpochDigits+1)), "ns", nil},
		"huge exponent":                    {json.Number("1e400"), "s", nil},
		"tiny exponent is epoch zero":      {json.Number("1e-400"), "s", at("1970-01-01T00:00:00Z")},
		"NaN":                              {math.NaN(), "ms", nil},
		"infinity":                         {math.Inf(-1), "ms", nil},
		"boolean":                          {true, "ms", nil},
		"null":                             {nil, "ms", nil},
		"unknown unit":                     {json.Number("1"), "h", nil},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := parseTimeIn(c.in, c.unit)
			switch {
			case c.want == nil && got != nil:
				t.Fatalf("parseTimeIn(%v, %q) = %v, want nil", c.in, c.unit, got.Format(time.RFC3339Nano))
			case c.want != nil && got == nil:
				t.Fatalf("parseTimeIn(%v, %q) = nil, want %v", c.in, c.unit, c.want.Format(time.RFC3339Nano))
			case c.want != nil && !got.Equal(*c.want):
				t.Fatalf("parseTimeIn(%v, %q) = %v, want %v", c.in, c.unit, got.Format(time.RFC3339Nano), c.want.Format(time.RFC3339Nano))
			case got != nil && got.Location() != time.UTC:
				t.Fatalf("parseTimeIn(%v, %q) is in %v, want UTC", c.in, c.unit, got.Location())
			}
		})
	}
}

// FuzzParseTimeIn checks that any number text parses without panicking in
// every unit, that each parsed time is in UTC within years 1 to 9999, and
// that an integer count of a unit round-trips exactly.
func FuzzParseTimeIn(f *testing.F) {
	for _, s := range []string{"1764583200", "1764583200123.5", "-1", "1764583200123456789", "1e9", "1e-400", "", "x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for unit, perUnit := range nanosPerUnit {
			for _, v := range []any{json.Number(s), s} {
				got := parseTimeIn(v, unit)
				if got == nil {
					continue
				}
				if got.Location() != time.UTC || got.Year() < 1 || got.Year() > 9999 {
					t.Fatalf("parseTimeIn(%q, %q) = %v: not UTC within years 1 to 9999", s, unit, got)
				}
				if n, ok := wholeCount(s); ok && perUnit == int64(time.Nanosecond) && got.UnixNano() != n {
					t.Fatalf("parseTimeIn(%q, ns) = %d ns, want %d", s, got.UnixNano(), n)
				}
			}
		}
	})
}

// wholeCount reads s as a whole number that fits an int64, the way the
// runtime reads a count without a fraction.
func wholeCount(s string) (int64, bool) {
	n := json.Number(strings.TrimSpace(s))
	if !epochString.MatchString(string(n)) || strings.Contains(string(n), ".") {
		return 0, false
	}
	v, err := n.Int64()
	return v, err == nil
}

func TestTimeFieldsUseTheirDeclaredUnit(t *testing.T) {
	body := decodeBody(t, `[{"s": 1000, "ns": 1700000000123456789, "iso": "2026-12-01T10:00:00Z"}]`)
	frame, err := toFrame("q", manifest.Frame{Rows: "$[*]", Fields: []manifest.Field{
		{Name: "detected", Path: "$.s", Type: "time"},
		{Name: "seconds", Path: "$.s", Type: "time", Unit: "s"},
		{Name: "millis", Path: "$.s", Type: "time", Unit: "ms"},
		{Name: "nanos", Path: "$.ns", Type: "time", Unit: "ns"},
		{Name: "isoWithUnit", Path: "$.iso", Type: "time", Unit: "ms"},
	}}, body, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []any{
		time.Unix(1000, 0).UTC(),
		time.Unix(1000, 0).UTC(),
		time.UnixMilli(1000).UTC(),
		time.Unix(0, 1700000000123456789).UTC(),
		nil,
	}
	for i, w := range want {
		if got := fieldValues(frame.Fields[i])[0]; got != w {
			t.Errorf("field %s = %v, want %v", frame.Fields[i].Name, got, w)
		}
	}
}
