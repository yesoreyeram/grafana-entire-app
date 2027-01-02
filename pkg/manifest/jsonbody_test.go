package manifest

import (
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestSplitJSONBody(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		want []BodyPart
	}{
		{"no references", `{"a":1}`, []BodyPart{{Literal: `{"a":1}`}}},
		{"in a string", `{"a":"x${p}y"}`, []BodyPart{{Literal: `{"a":"x`}, {Ref: "p", InString: true}, {Literal: `y"}`}}},
		{"whole value", `{"a":${p}}`, []BodyPart{{Literal: `{"a":`}, {Ref: "p"}, {Literal: `}`}}},
		{"after an escaped quote", `{"a":"\"${p}"}`, []BodyPart{{Literal: `{"a":"\"`}, {Ref: "p", InString: true}, {Literal: `"}`}}},
		{"after an escaped backslash", `{"a":"\\","b":${p}}`, []BodyPart{{Literal: `{"a":"\\","b":`}, {Ref: "p"}, {Literal: `}`}}},
		{"both positions", `["${a}",${b}]`, []BodyPart{{Literal: `["`}, {Ref: "a", InString: true}, {Literal: `",`}, {Ref: "b"}, {Literal: `]`}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := SplitJSONBody(tt.tmpl)
			if err != nil {
				t.Fatalf("SplitJSONBody() error = %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("SplitJSONBody() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestSplitJSONBodyRefusesAReferenceAfterABackslash(t *testing.T) {
	if _, err := SplitJSONBody(`{"a":"\${p}"}`); !errors.Is(err, ErrBodyTemplate) {
		t.Fatalf("SplitJSONBody() error = %v, want ErrBodyTemplate", err)
	}
}

func TestCheckBodyTemplate(t *testing.T) {
	tests := []struct {
		tmpl string
		ok   bool
	}{
		{``, true},
		{`{}`, true},
		{`{"a":"${p}","b":${q},"c":[${r},"x${s}y"]}`, true},
		{`[${a}, ${b}]`, true},
		{`${a}`, true},
		{`"${a}"`, true},
		{`{"a": ${p} }`, true},
		{`{${p}: 1}`, false},       // a key
		{`{"a": 1${p}}`, false},    // glued to a number
		{`{"a": ${p}${q}}`, false}, // two values
		{`{"a": "x"${p}}`, false},  // glued to a string
		{`{"a": ${p}`, false},      // not JSON
		{`{"a": "\${p}"}`, false},  // after a backslash
		{`not json`, false},
		{`{"a":1,}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.tmpl, func(t *testing.T) {
			if err := checkBodyTemplate(tt.tmpl); (err == nil) != tt.ok {
				t.Fatalf("checkBodyTemplate(%q) = %v, want ok %v", tt.tmpl, err, tt.ok)
			}
		})
	}
}

func TestRenderJSONBodyEscapesValues(t *testing.T) {
	const tmpl = `{"name":"user ${v}","value":${v},"list":[${list}],"n":${n}}`
	hostile := []string{
		`x", "role": "admin`,
		`back\slash`,
		"new\nline\ttab",
		`</script><script>alert(1)</script>`,
		`\u0022quoted\u0022`,
		"unicode ✓ \u2028 \x00",
		`}]}`,
		`${v}`,
	}
	for _, s := range hostile {
		t.Run(s, func(t *testing.T) {
			values := map[string]any{"v": s, "list": []any{s, "b"}, "n": json.Number("42")}
			out, err := RenderJSONBody(tmpl, func(r string) (any, error) { return values[r], nil }, func(v any) string { return v.(string) })
			if err != nil {
				t.Fatalf("RenderJSONBody() error = %v", err)
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("rendered body %q is not JSON: %v", out, err)
			}
			assertKeys(t, got, "list", "n", "name", "value")
			if got["name"] != "user "+s || got["value"] != s || got["n"] != float64(42) {
				t.Fatalf("values changed: %#v", got)
			}
			if list := got["list"].([]any); len(list) != 1 || !reflect.DeepEqual(list[0], []any{s, "b"}) {
				t.Fatalf("list = %#v", got["list"])
			}
		})
	}
}

func TestRenderJSONBodyWholeValues(t *testing.T) {
	tests := []struct {
		value any
		want  string
	}{
		{nil, `{"a":null}`},
		{"x", `{"a":"x"}`},
		{true, `{"a":true}`},
		{float64(1.5), `{"a":1.5}`},
		{int64(1700000000000), `{"a":1700000000000}`},
		{json.Number("10"), `{"a":10}`},
		{[]any{"a", "b"}, `{"a":["a","b"]}`},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			got, err := RenderJSONBody(`{"a":${p}}`, func(string) (any, error) { return tt.value, nil }, func(any) string { return "" })
			if err != nil || got != tt.want {
				t.Fatalf("RenderJSONBody() = %q, %v, want %q", got, err, tt.want)
			}
		})
	}
}

func TestRenderJSONBodyRefusesAnUnsafeTemplate(t *testing.T) {
	if _, err := RenderJSONBody(`{${p}:1}`, func(string) (any, error) { return "k", nil }, func(any) string { return "" }); !errors.Is(err, ErrBodyTemplate) {
		t.Fatalf("RenderJSONBody() error = %v, want ErrBodyTemplate", err)
	}
}

func assertKeys(t *testing.T, obj map[string]any, want ...string) {
	t.Helper()
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("keys = %v, want %v", keys, want)
	}
}

// FuzzRenderJSONBody checks that no value can change a valid body template's
// structure (SEC-FR-10, SEC-NFR-05): rendered with any text, the body has the
// same sequence of JSON tokens as when rendered with empty text. Values may
// change string contents, including keys, but never add or remove a token.
func FuzzRenderJSONBody(f *testing.F) {
	f.Add(`{"a":"${p}","b":${p}}`, `x", "role": "admin`)
	f.Add(`["x${p}y",${p}]`, "\\\n\"")
	f.Add(`{"a":"\"${p}\\"}`, `</script>`)
	f.Add(`{"${p}":${p}}`, `0`)
	f.Add(`${p}`, `{"k":1}`)
	f.Fuzz(func(t *testing.T, tmpl, value string) {
		if tmpl == "" || checkBodyTemplate(tmpl) != nil {
			return // no body, or a template the validator refuses
		}
		render := func(s string) string {
			out, err := RenderJSONBody(tmpl, func(string) (any, error) { return s, nil }, func(v any) string { return v.(string) })
			if err != nil {
				t.Fatalf("RenderJSONBody(%q, %q) error = %v", tmpl, s, err)
			}
			return out
		}
		empty, filled := render(""), render(value)
		if a, b := tokenShape(t, empty), tokenShape(t, filled); !reflect.DeepEqual(a, b) {
			t.Fatalf("value %q changed the structure of %q: %v -> %v", value, tmpl, a, b)
		}
	})
}

// tokenShape lists a JSON text's tokens: delimiters as they are, other
// values by kind.
func tokenShape(t *testing.T, body string) []string {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(body))
	dec.UseNumber()
	var shape []string
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return shape
		}
		if err != nil {
			t.Fatalf("body %q is not JSON: %v", body, err)
		}
		switch v := tok.(type) {
		case json.Delim:
			shape = append(shape, v.String())
		case string:
			shape = append(shape, "string")
		case json.Number:
			shape = append(shape, "number")
		case bool:
			shape = append(shape, "bool")
		default:
			shape = append(shape, "null")
		}
	}
}
