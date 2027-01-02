package plugin

import (
	"encoding/json"
	"math"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

func TestNumberSecretsInLiteral(t *testing.T) {
	tests := []struct {
		name, secret, literal string
		want                  bool
	}{
		{"equal", "123456", "123456", true},
		{"negative", "123456", "-123456", true},
		{"inside a longer number", "123456", "91234567", true},
		{"after the point", "123456", "0.123456", true},
		{"another number", "123456", "123457", false},
		{"digits split by the point", "123456", "123.456", false},
		{"every digit of a large integer", "9007199254740993", "9007199254740993", true},
		{"exponent", "1000000000000000000000", "1e21", true},
		{"exponent with a fraction", "123456", "1.23456E+5", true},
		{"negative exponent", "123456", "12345600e-2", true},
		{"negative exponent below one", "15", "1.5e-3", true},
		{"exact expansion contains it", "1000000000000000", "1e16", true},
		{"float64 rounds into it", "1000000000000000", "9999999999999999", true},
		{"another exponent", "123456", "1e21", false},
		{"expansion too long", "123456", "1e1101", true},
		{"tiny expansion too long", "123456", "1e-1101", true},
		{"exponent out of range", "123456", "1e99999999999999999999", true},
		{"leading zeros are lost", "007123", "7123", true},
		{"leading zeros with a zero fraction", "007123", "7123.00", true},
		{"leading zeros need the same value", "007123", "17123", false},
		{"leading zeros and a fraction", "007123", "7123.5", false},
		{"only zeros", "000", "0", true},
		{"not a number", "123456", "abc", false},
		{"not only digits", "12a", "12", false},
		{"empty secret", "", "12", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := newNumberSecrets([]string{tt.secret}).inLiteral(tt.literal); got != tt.want {
				t.Errorf("inLiteral(%q) with secret %q = %v, want %v", tt.literal, tt.secret, got, tt.want)
			}
		})
	}
}

func TestNumberSecretsInFloat(t *testing.T) {
	tests := []struct {
		name, secret string
		value        float64
		bitSize      int
		want         bool
	}{
		{"equal", "123456", 123456, 64, true},
		{"large", "1000000000000000", 1e16, 64, true},
		{"fraction", "123456", 0.5123456, 64, true},
		{"digits only the exact value has", "12345678901234567168", 12345678901234567890, 64, true},
		{"float32", "123456", float64(float32(9.123456)), 32, true},
		{"another number", "123456", 42.5, 64, false},
		{"NaN", "123456", math.NaN(), 64, false},
		{"infinity", "123456", math.Inf(1), 64, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := newNumberSecrets([]string{tt.secret}).inFloat(tt.value, tt.bitSize); got != tt.want {
				t.Errorf("inFloat(%v) with secret %q = %v, want %v", tt.value, tt.secret, got, tt.want)
			}
		})
	}
}

func TestExactDecimal(t *testing.T) {
	for _, f := range []float64{0, 1, -1, 0.1, 2.5, 1e22, 1.0 / 3, math.MaxFloat64, math.SmallestNonzeroFloat64, 0x1p-1022} {
		got, ok := new(big.Rat).SetString(exactDecimal(f))
		if !ok || got.Cmp(new(big.Rat).SetFloat64(f)) != 0 {
			t.Errorf("exactDecimal(%v) = %s, not its exact value", f, exactDecimal(f))
		}
	}
}

func TestToFrameWithholdsNumbers(t *testing.T) {
	number := func(typ, unit string) []manifest.Field {
		return []manifest.Field{{Name: "n", Path: "$.n", Type: typ, Unit: unit}}
	}
	tests := []struct {
		name, secret, rows string
		fields             []manifest.Field
		wantType           data.FieldType
		want               string // the column as JSON
		notice             bool
	}{
		{"number", "123456", `[{"n":91234567},{"n":5}]`, number("number", ""), data.FieldTypeNullableFloat64, `[null,5]`, true},
		{"inferred number keeps its type", "123456", `[{"n":123456},{"n":5}]`, nil, data.FieldTypeNullableFloat64, `[null,5]`, true},
		{"rounded away in a float column", "9007199254740993", `[{"n":9007199254740993},{"n":1.5}]`, number("number", ""), data.FieldTypeNullableFloat64, `[null,1.5]`, true},
		{"exponent", "1000000000000000000000", `[{"n":1e21}]`, number("number", ""), data.FieldTypeNullableFloat64, `[null]`, true},
		{"numeric text", "9007199254740993", `[{"n":" 9007199254740993 "},{"n":1.5}]`, number("number", ""), data.FieldTypeNullableFloat64, `[null,1.5]`, true},
		{"hexadecimal text", "123456", `[{"n":"0x1E240p0"}]`, number("number", ""), data.FieldTypeNullableFloat64, `[null]`, true},
		{"text column", "123456", `[{"n":91234567},{"n":5}]`, number("string", ""), data.FieldTypeNullableString, `[null,"5"]`, true},
		{"nested", "123456", `[{"n":{"a":[91234567,1]}}]`, number("string", ""), data.FieldTypeNullableString, `["{\"a\":[null,1]}"]`, true},
		{"epoch", "1700000000", `[{"n":1700000000},{"n":"1700000000"}]`, number("time", "s"), data.FieldTypeNullableTime, `[null,null]`, true},
		{"date text stays", "2023", `[{"n":"2023-11-14T00:00:00Z"}]`, number("time", ""), data.FieldTypeNullableTime, `["2023-11-14T00:00:00Z"]`, false},
		{"other numbers stay", "123456", `[{"n":1.5},{"n":7}]`, nil, data.FieldTypeNullableFloat64, `[1.5,7]`, false},
		{"secret with letters", "tok-1", `[{"n":1}]`, nil, data.FieldTypeNullableFloat64, `[1]`, false},
		{"short secret", "7", `[{"n":17},{"n":5}]`, nil, data.FieldTypeNullableFloat64, `[null,5]`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newFrameRedactor([]string{tt.secret})
			frame, err := toFrame("q", manifest.Frame{Rows: "$[*]", Fields: tt.fields}, decodeBody(t, tt.rows), r.numbers)
			if err != nil {
				t.Fatal(err)
			}
			r.apply(frame)
			if got := frame.Fields[0].Type(); got != tt.wantType {
				t.Errorf("type = %s, want %s", got, tt.wantType)
			}
			if got := columnJSON(t, frame.Fields[0]); got != tt.want {
				t.Errorf("column = %s, want %s", got, tt.want)
			}
			if got := hasNumberNotice(frame); got != tt.notice {
				t.Errorf("withheld notice = %v, want %v", got, tt.notice)
			}
		})
	}
}

// SQL results arrive as typed columns, which may not hold null.
func TestFrameRedactorWithholdsTypedNumbers(t *testing.T) {
	hit := int64(91234567)
	tests := map[string]struct {
		secret string
		field  *data.Field
		want   string
	}{
		"int64":          {"123456", data.NewField("v", data.Labels{"a": "b"}, []int64{1, hit}), `[1,null]`},
		"nullable int64": {"123456", data.NewField("v", nil, []*int64{nil, &hit}), `[null,null]`},
		"int32":          {"123456", data.NewField("v", nil, []int32{1, 91234567}), `[1,null]`},
		"int16":          {"123", data.NewField("v", nil, []int16{1, 1234}), `[1,null]`},
		"int8":           {"12", data.NewField("v", nil, []int8{1, 12}), `[1,null]`},
		"uint64":         {"18446744073709551615", data.NewField("v", nil, []uint64{1, math.MaxUint64}), `[1,null]`},
		"uint32":         {"123456", data.NewField("v", nil, []uint32{1, 123456}), `[1,null]`},
		"uint16":         {"123", data.NewField("v", nil, []uint16{1, 1234}), `[1,null]`},
		"uint8":          {"123", data.NewField("v", nil, []uint8{1, 123}), `[1,null]`},
		"float64":        {"123456", data.NewField("v", nil, []float64{1.5, 123456}), `[1.5,null]`},
		"float32":        {"123456", data.NewField("v", nil, []float32{1.5, 123456}), `[1.5,null]`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			labels := tt.field.Labels.String()
			frame := data.NewFrame("q", tt.field)
			newFrameRedactor([]string{tt.secret}).apply(frame)
			f := frame.Fields[0]
			if got := columnJSON(t, f); got != tt.want {
				t.Errorf("column = %s, want %s", got, tt.want)
			}
			if f.Name != "v" || f.Labels.String() != labels {
				t.Errorf("field is %q %v, want its name and labels kept", f.Name, f.Labels)
			}
			if !hasNumberNotice(frame) {
				t.Error("want a notice about the withheld numbers")
			}
		})
	}
}

// AUTH-SEC-03: an API key made of digits, echoed inside a number, reaches no
// frame, on a connection of any auth type.
func TestQueryFramesHideNumericEchoes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"n":91234567,"other":1}`))
	}))
	t.Cleanup(srv.Close)
	for authType, secret := range map[string]string{"apiKey": "apiKey", "bearer": "token", "basic": "password"} {
		t.Run(authType, func(t *testing.T) {
			ds := newDS(t, srv.URL, map[string]any{"authType": authType, "username": "reader"}, map[string]string{secret: "123456"})
			ds.source = staticSource{mustManifest(t, echoManifest)}
			res := run(t, ds, `{"queryId":"echo"}`)
			if res.Error != nil {
				t.Fatal(res.Error)
			}
			raw, err := json.Marshal(res.Frames[0])
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "123456") || !hasNumberNotice(res.Frames[0]) {
				t.Errorf("frame = %s, want the number withheld with a notice", raw)
			}
			if other, _ := res.Frames[0].Fields[1].ConcreteAt(0); other != 1.0 {
				t.Errorf("other = %v, want 1", other)
			}
		})
	}
}

func TestPreviewBodyMasksNumbers(t *testing.T) {
	const secret = "1000000000000000000000"
	blank := strings.Repeat(" ", maxPreviewedBytes-secretMarginBytes)
	tests := []struct{ name, contentType, body, want string }{
		{"exponent", jsonType, `{"token_count":1e21,"n":[1e21,5]}`, `{"token_count":"***","n":["***",5]}`},
		{"JSON in a string", jsonType, `{"echo":"{\"n\":1e21}"}`, `{"echo":"{\"n\":\"***\"}"}`},
		{"rounds into it", jsonType, `{"n":999999999999999999999.99999}`, `{"n":"***"}`},
		{"number alone", "text/plain", `1e21`, `"***"`},
		{"other numbers", jsonType, `{"n":1e20}`, `{"n":1e20}`},
		{"number cut at the end of what is read", jsonType, `{"n":` + blank[:len(blank)-7] + `1.0e21` + strings.Repeat(" ", secretMarginBytes) + `}`, `{…`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := previewBody([]byte(tt.body), tt.contentType, 100, redactWords(secret), newNumberSecrets([]string{secret}))
			if got != tt.want {
				t.Errorf("preview = %s, want %s", got, tt.want)
			}
		})
	}
}

func hasNumberNotice(frame *data.Frame) bool {
	if frame.Meta == nil {
		return false
	}
	for _, n := range frame.Meta.Notices {
		if n.Text == withheldNumberNotice {
			return true
		}
	}
	return false
}

// columnJSON is a field's values as a JSON array.
func columnJSON(t *testing.T, f *data.Field) string {
	t.Helper()
	values := make([]any, f.Len())
	for i := range values {
		values[i] = f.At(i)
	}
	raw, err := json.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// FuzzPlainDecimal checks the expansion against exact arithmetic.
func FuzzPlainDecimal(f *testing.F) {
	for _, s := range []string{"0", "-1.5e-3", "1e21", "12.50E+1", "1e1100", "1e-99999999999999999999", "+.5", "5."} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		plain, ok := plainDecimal(s)
		if !ok {
			if json.Valid([]byte(s)) && strings.Trim(s, "0123456789+-.eE") == "" {
				t.Fatalf("plainDecimal(%q) refused a JSON number", s)
			}
			return
		}
		if plain == "" {
			return // too long to write out
		}
		if strings.HasPrefix(s, "-") {
			plain = "-" + plain
		}
		got, gotOK := new(big.Rat).SetString(plain)
		want, wantOK := new(big.Rat).SetString(s)
		if !gotOK || !wantOK || got.Cmp(want) != 0 {
			t.Fatalf("plainDecimal(%q) = %q, another value", s, plain)
		}
	})
}

// BenchmarkFrameRedactorNumbers measures a large number column on a connection
// with a digit-only secret; fractions cost most, since their exact value has
// about 50 digits.
func BenchmarkFrameRedactorNumbers(b *testing.B) {
	values := make([]float64, 100_000)
	for i := range values {
		values[i] = float64(i) / 7
	}
	for b.Loop() {
		newFrameRedactor([]string{"98765432109876"}).apply(data.NewFrame("q", data.NewField("v", nil, values)))
	}
}
