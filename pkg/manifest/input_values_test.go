package manifest

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestIsNumberText(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"0", true},
		{"10", true},
		{"-3.5", true},
		{"1e3", true},
		{"2.5E-4", true},
		{" 42 ", true},
		{"\t5\n", true},
		{"\u00a05", false},
		{"", false},
		{" ", false},
		{"abc", false},
		{"12abc", false},
		{"01", false},
		{".5", false},
		{"5.", false},
		{"+1", false},
		{"0x10", false},
		{"1_000", false},
		{"NaN", false},
		{"Infinity", false},
		{"1,2", false},
		{"$limit", false},
	}
	for _, tt := range tests {
		if got := IsNumberText(tt.in); got != tt.want {
			t.Errorf("IsNumberText(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestCheckValue(t *testing.T) {
	number := &Input{Key: "limit", Type: InputNumber}
	text := &Input{Key: "q"}
	sel := &Input{Key: "region", Type: InputSelect, Options: []string{"eu", "us"}}
	multi := &Input{Key: "tags", Type: InputMultiSelect, Options: []string{"a", "b"}}
	open := &Input{Key: "env", Type: InputSelect}
	tests := []struct {
		name         string
		in           *Input
		value        any
		checkOptions bool
		wantErr      string
	}{
		{"number text", number, "25", true, ""},
		{"JSON number", number, float64(25), true, ""},
		{"json.Number", number, json.Number("2.5"), true, ""},
		{"number list", number, []any{"1", float64(2)}, true, ""},
		{"empty number", number, "", true, ""},
		{"no value", number, nil, true, ""},
		{"empty list", number, []any{}, true, ""},
		{"not a number", number, "ten", true, `must be a number, not "ten"`},
		{"boolean is not a number", number, true, true, `must be a number, not "true"`},
		{"one bad element", number, []any{"1", "x"}, true, `must be a number, not "x"`},
		{"unresolved variable", number, "$limit", false, `must be a number, not "$limit"`},
		{"text takes anything", text, "anything at all", true, ""},
		{"option", sel, "eu", true, ""},
		{"not an option", sel, "mars", true, `must be one of the options, not "mars"`},
		{"from a variable", sel, "mars", false, ""},
		{"options are case sensitive", sel, "EU", true, `not "EU"`},
		{"multiselect options", multi, []any{"a", "b"}, true, ""},
		{"multiselect bad element", multi, []any{"a", "c"}, true, `must be one of the options, not "c"`},
		{"select without options", open, "anything", true, ""},
		{"long value is shortened", number, strings.Repeat("x", 200), true, strings.Repeat("x", maxQuotedValue) + `…"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.in.CheckValue(tt.value, tt.checkOptions)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("CheckValue() unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("CheckValue() error = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

// Whatever IsNumberText accepts is a JSON number, so a number input's value
// means the same in every place it can be used.
func FuzzIsNumberText(f *testing.F) {
	for _, seed := range []string{"0", "-1.5e3", " 7 ", "01", "1e", "0x1p-2", "NaN", "１", "\u00a05"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if !IsNumberText(s) {
			return
		}
		var n json.Number
		if err := json.Unmarshal([]byte(TrimNumberText(s)), &n); err != nil {
			t.Fatalf("IsNumberText(%q) is true, but it is not a JSON number: %v", s, err)
		}
	})
}
