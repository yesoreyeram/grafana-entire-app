package manifest

import "testing"

func TestCheckNumberDefault(t *testing.T) {
	tests := []struct {
		name    string
		value   any
		wantErr string
	}{
		{name: "no default", value: nil},
		{name: "integer", value: float64(10)},
		{name: "negative fraction", value: -2.5},
		{name: "large exponent", value: 1e21},
		{name: "small exponent", value: 1.5e-7},
		{name: "number text", value: "42"},
		{name: "number text with JSON whitespace", value: "\t7\n"},
		{name: "empty text", value: ""},
		{name: "word", value: "ten", wantErr: `default must be a number, not "ten"`},
		{name: "blank text", value: " ", wantErr: `default must be a number, not " "`},
		{name: "hex text", value: "0x10", wantErr: `default must be a number, not "0x10"`},
		{name: "leading zero", value: "010", wantErr: `default must be a number, not "010"`},
		{name: "boolean", value: false, wantErr: `default must be a number, not "false"`},
		{name: "list of numbers", value: []any{float64(1)}, wantErr: "default must be one number, not a list"},
		{name: "empty list", value: []any{}, wantErr: "default must be one number, not a list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := Input{Key: "n", Type: InputNumber, Default: tt.value}
			err := in.checkNumberDefault()
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tt.wantErr {
				t.Fatalf("checkNumberDefault(%#v) = %q, want %q", tt.value, got, tt.wantErr)
			}
		})
	}
}

func TestValidateInputChecksNumberDefaultsOnly(t *testing.T) {
	// Text defaults of other types are not numbers and stay valid.
	for _, typ := range []string{InputString, InputSelect, InputMultiSelect} {
		in := Input{Key: "k", Type: typ, Default: "abc"}
		if err := validateInput(&in, queryParamTypes); err != nil {
			t.Fatalf("validateInput(%s default \"abc\") = %v, want nil", typ, err)
		}
	}
}
