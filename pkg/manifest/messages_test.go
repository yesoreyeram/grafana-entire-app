package manifest

import (
	"encoding/json"
	"testing"
	"unicode/utf8"
)

func TestQuote(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", `""`},
		{"plain", `"plain"`},
		{`a"b\c`, `"a\"b\\c"`},
		{"\b\f\n\r\t", `"\b\f\n\r\t"`},
		{"\x00\x1f", `"\u0000\u001f"`},
		{"\x7f é 😀 \u2028", "\"\x7f é 😀 \u2028\""}, // JSON.stringify keeps these as is
	}
	for _, tt := range tests {
		if got := quote(tt.in); got != tt.want {
			t.Errorf("quote(%q) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

func TestFormatNumber(t *testing.T) {
	// The values String(number) gives in JavaScript.
	tests := []struct {
		in   float64
		want string
	}{
		{0, "0"}, {1, "1"}, {-2.5, "-2.5"}, {0.1, "0.1"}, {1e-6, "0.000001"}, {1.5e-7, "1.5e-7"},
		{1e20, "100000000000000000000"}, {1e21, "1e+21"}, {-1.25e300, "-1.25e+300"},
	}
	for _, tt := range tests {
		if got := formatNumber(tt.in); got != tt.want {
			t.Errorf("formatNumber(%v) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

func TestFormatValue(t *testing.T) {
	tests := []struct {
		in   any
		want string
	}{{"a", "a"}, {2.0, "2"}, {true, "true"}, {false, "false"}}
	for _, tt := range tests {
		if got := formatValue(tt.in); got != tt.want {
			t.Errorf("formatValue(%v) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

func TestIsBlank(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{{"", true}, {" \t\r\n", true}, {"\u00a0", false}, {"\u0085", false}, {" a ", false}}
	for _, tt := range tests {
		if got := isBlank(tt.in); got != tt.want {
			t.Errorf("isBlank(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestIsToken(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"X-Api-Key", true}, {"a!#$%&'*+-.^_`|~9", true}, {"", false}, {" Host", false},
		{"X Id", false}, {"X:Key", false}, {"é", false}, {"a\r\nb", false}, {`"x"`, false},
	}
	for _, tt := range tests {
		if got := isToken(tt.in); got != tt.want {
			t.Errorf("isToken(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

// FuzzQuote checks that quote always gives a JSON string that decodes back to
// its input, as JSON.stringify does.
func FuzzQuote(f *testing.F) {
	for _, s := range []string{"", "a\"b", "\x00\n", "é😀"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if !utf8.ValidString(s) {
			return // decoded JSON text is always valid UTF-8
		}
		var back string
		if err := json.Unmarshal([]byte(quote(s)), &back); err != nil {
			t.Fatalf("quote(%q) = %s is not JSON: %v", s, quote(s), err)
		}
		if back != s {
			t.Fatalf("quote(%q) decodes to %q", s, back)
		}
	})
}
