package plugin

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// decodeBody decodes a response body the way doJSON does.
func decodeBody(t *testing.T, body string) any {
	t.Helper()
	v, err := decodeJSON([]byte(body), "application/json", redactWords("s3cret"))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// fieldValues returns a field's cells as plain values (nil for null).
func fieldValues(f *data.Field) []any {
	out := make([]any, f.Len())
	for i := range out {
		if v, ok := f.ConcreteAt(i); ok {
			out[i] = v
		}
	}
	return out
}

func TestNumberFieldsKeepIntegerPrecision(t *testing.T) {
	cases := []struct {
		name       string
		rows       string
		wantType   data.FieldType
		want       []any
		wantNotice string
	}{
		{"small integers stay float64", `[1, -2, null, "3"]`, data.FieldTypeNullableFloat64,
			[]any{1.0, -2.0, nil, 3.0}, ""},
		{"fractions and exponents are float64", `[1.5, 2e3, "4.25"]`, data.FieldTypeNullableFloat64,
			[]any{1.5, 2000.0, 4.25}, ""},
		{"2^53 is still exact as float64", `[9007199254740992]`, data.FieldTypeNullableFloat64,
			[]any{9007199254740992.0}, ""},
		{"integer above 2^53 becomes int64", `[9007199254740993, 1, null]`, data.FieldTypeNullableInt64,
			[]any{int64(9007199254740993), int64(1), nil}, `field "n": 1 integer value is above 2^53: exact in alerts and expressions, but panels show it rounded; declare the field as type string to display every digit`},
		{"negative integer below -2^53 becomes int64", `[-9007199254740993]`, data.FieldTypeNullableInt64,
			[]any{int64(-9007199254740993)}, "1 integer value is above 2^53"},
		{"numeric text above 2^53 becomes int64", `[" 9007199254740993 "]`, data.FieldTypeNullableInt64,
			[]any{int64(9007199254740993)}, "1 integer value is above 2^53"},
		{"int64 extremes", `[9223372036854775807, -9223372036854775808]`, data.FieldTypeNullableInt64,
			[]any{int64(math.MaxInt64), int64(math.MinInt64)}, "2 integer values are above 2^53: exact in alerts and expressions, but panels show them rounded"},
		{"above int64 becomes uint64", `[18446744073709551615, 7, null]`, data.FieldTypeNullableUint64,
			[]any{uint64(math.MaxUint64), uint64(7), nil}, "1 integer value is above 2^53"},
		{"large integer with a fraction is rounded with a notice", `[9007199254740993, 1.5]`, data.FieldTypeNullableFloat64,
			[]any{9007199254740992.0, 1.5}, `field "n": 1 integer value is too large to hold exactly alongside the other values and was rounded`},
		{"uint64 with a negative value is rounded with a notice", `[18446744073709551615, -1]`, data.FieldTypeNullableFloat64,
			[]any{18446744073709551615.0, -1.0}, `field "n": 1 integer value is`},
		{"integers beyond 64 bits are rounded with a notice", `[123456789012345678901234567890, 99999999999999999999]`, data.FieldTypeNullableFloat64,
			[]any{1.2345678901234568e29, 1e20}, `field "n": 2 integer values are too large to hold exactly alongside the other values and were rounded; declare the field as type string to keep them exact`},
		{"non-numbers are null", `[true, "abc", {"a":1}, [1]]`, data.FieldTypeNullableFloat64,
			[]any{nil, nil, nil, nil}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			frame, err := toFrame("q", manifest.Frame{Rows: "$[*]", Fields: []manifest.Field{{Name: "n", Path: "$", Type: "number"}}}, decodeBody(t, c.rows))
			if err != nil {
				t.Fatal(err)
			}
			f := frame.Fields[0]
			if f.Type() != c.wantType {
				t.Fatalf("type = %s, want %s", f.Type(), c.wantType)
			}
			if got := fieldValues(f); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("values = %#v, want %#v", got, c.want)
			}
			assertNotice(t, frame, c.wantNotice)
		})
	}
}

func assertNotice(t *testing.T, frame *data.Frame, want string) {
	t.Helper()
	if want == "" {
		if frame.Meta != nil && len(frame.Meta.Notices) > 0 {
			t.Fatalf("unexpected notices %+v", frame.Meta.Notices)
		}
		return
	}
	if frame.Meta == nil || len(frame.Meta.Notices) != 1 {
		t.Fatalf("want one notice containing %q, got meta %+v", want, frame.Meta)
	}
	n := frame.Meta.Notices[0]
	wantSeverity := data.NoticeSeverityWarning
	if strings.Contains(want, "above 2^53") {
		wantSeverity = data.NoticeSeverityInfo
	}
	if n.Severity != wantSeverity || !strings.Contains(n.Text, want) {
		t.Fatalf("notice = %+v, want severity %s containing %q", n, wantSeverity, want)
	}
}

func TestInferredFieldsKeepIntegerPrecision(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		wantType data.FieldType
		want     any
	}{
		{"small integer", `[{"id": 42}]`, data.FieldTypeNullableFloat64, 42.0},
		{"2^53 is a number", `[{"id": 9007199254740992}]`, data.FieldTypeNullableFloat64, 9007199254740992.0},
		{"integer above 2^53 is text", `[{"id": 9007199254740993}]`, data.FieldTypeNullableString, "9007199254740993"},
		{"negative integer below -2^53 is text", `[{"id": -9007199254740993}]`, data.FieldTypeNullableString, "-9007199254740993"},
		{"uint64 maximum is text", `[{"id": 18446744073709551615}]`, data.FieldTypeNullableString, "18446744073709551615"},
		{"integer beyond 64 bits is text", `[{"id": 123456789012345678901234567890}]`, data.FieldTypeNullableString, "123456789012345678901234567890"},
		{"large float", `[{"id": 1.7976931348623157e308}]`, data.FieldTypeNullableFloat64, math.MaxFloat64},
		{"exponent form", `[{"id": 1E3}]`, data.FieldTypeNullableFloat64, 1000.0},
		{"scalar row", `[9007199254740993]`, data.FieldTypeNullableString, "9007199254740993"},
		{"later large rows of a small first row are int64", `[{"id": 1}, {"id": 9007199254740993}]`, data.FieldTypeNullableInt64, int64(1)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			frame, err := toFrame("q", manifest.Frame{Rows: "$"}, decodeBody(t, c.body))
			if err != nil {
				t.Fatal(err)
			}
			f := frame.Fields[0]
			if f.Type() != c.wantType {
				t.Fatalf("type = %s, want %s", f.Type(), c.wantType)
			}
			if got := fieldValues(f)[0]; got != c.want {
				t.Fatalf("value = %#v, want %#v", got, c.want)
			}
		})
	}
}

func TestStringAndTimeFieldsReadJSONNumbers(t *testing.T) {
	body := decodeBody(t, `[{"id": 9007199254740993, "big": 1e400, "at": 1700000000, "atMs": 1.7000000005e12}]`)
	frame, err := toFrame("q", manifest.Frame{Rows: "$[*]", Fields: []manifest.Field{
		{Name: "id", Path: "$.id"},
		{Name: "big", Path: "$.big"},
		{Name: "at", Path: "$.at", Type: "time"},
		{Name: "atMs", Path: "$.atMs", Type: "time"},
		{Name: "tooBig", Path: "$.big", Type: "time"},
	}}, body)
	if err != nil {
		t.Fatal(err)
	}
	got := fieldValues(frame.Fields[0])[0]
	if got != "9007199254740993" {
		t.Errorf("string field = %#v, want the integer's exact digits", got)
	}
	if got := fieldValues(frame.Fields[1])[0]; got != "1e400" {
		t.Errorf("string field = %#v, want the number as sent", got)
	}
	wantTimes := []any{time.Unix(1700000000, 0).UTC(), time.UnixMilli(1700000000500).UTC(), nil}
	for i, want := range wantTimes {
		if got := fieldValues(frame.Fields[2+i])[0]; got != want {
			t.Errorf("time field %s = %v, want %v", frame.Fields[2+i].Name, got, want)
		}
	}
}

func TestDecodeJSONKeepsNumbersAndRejectsTrailingData(t *testing.T) {
	got, err := decodeJSON([]byte(`{"id": 9007199254740993, "f": 0.1}`), "application/json", redactWords("s3cret"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"id": json.Number("9007199254740993"), "f": json.Number("0.1")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("decodeJSON = %#v, want %#v", got, want)
	}
	for _, body := range []string{`{"a":1} {"b":2}`, `[1]]`, `1 x`} {
		if _, err := decodeJSON([]byte(body), "application/json", redactWords("s3cret")); err == nil ||
			!strings.Contains(err.Error(), "invalid data after the top-level value") {
			t.Errorf("decodeJSON(%q) error = %v, want trailing data refused", body, err)
		}
	}
	if v, err := decodeJSON([]byte("{\"a\":1}\n  \n"), "application/json", nil); err != nil || v == nil {
		t.Errorf("trailing whitespace: %v %v", v, err)
	}
}

func TestQueryKeepsLargeIntegersAndReportsRounding(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"users":[{"name":"ann","logins":9007199254740993},{"name":"bob","logins":0.5}]}`))
	}))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{"authType": "basic", "username": "bob", "config": map[string]any{"team": "core"}}, map[string]string{"password": "pw"})

	res := run(t, ds, `{"queryId":"users"}`)
	if res.Error != nil {
		t.Fatal(res.Error)
	}
	frame := res.Frames[0]
	if frame.Meta == nil || frame.Meta.ExecutedQueryString == "" || frame.Meta.Custom == nil {
		t.Fatalf("request summary lost: %+v", frame.Meta)
	}
	assertNotice(t, frame, `field "logins": 1 integer value is too large`)

	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"users":[{"name":"ann","logins":9007199254740993}]}`))
	})
	res = run(t, ds, `{"queryId":"users"}`)
	if got := fieldValues(res.Frames[0].Fields[1])[0]; got != int64(9007199254740993) {
		t.Fatalf("logins = %#v, want exact int64", got)
	}
	assertNotice(t, res.Frames[0], `field "logins": 1 integer value is above 2^53`)
}

func FuzzReadNumber(f *testing.F) {
	for _, s := range []string{"0", "-1", "9007199254740993", "18446744073709551615", "1e400", "1.5", "+7", " 12 ", "abc", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n := readNumber(s)
		trimmed := strings.TrimSpace(s)
		if i, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			if n.kind != numberInt || n.i != i {
				t.Fatalf("readNumber(%q) = %+v, want int %d", s, n, i)
			}
			if i >= 0 && strconv.FormatUint(n.u, 10) != strconv.FormatInt(i, 10) {
				t.Fatalf("readNumber(%q).u = %d, want %d", s, n.u, i)
			}
		}
		if u, err := strconv.ParseUint(trimmed, 10, 64); err == nil && u > math.MaxInt64 && (n.kind != numberUint || n.u != u) {
			t.Fatalf("readNumber(%q) = %+v, want uint %d", s, n, u)
		}
		frame, err := toFrame("q", manifest.Frame{Rows: "$[*]", Fields: []manifest.Field{{Name: "n", Path: "$", Type: "number"}}}, []any{s, nil})
		if err != nil || frame.Fields[0].Len() != 2 {
			t.Fatalf("toFrame: %v", err)
		}
	})
}
