package manifest

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// jsonNumber is the JSON number grammar. A number input's text must match it
// (after TrimNumberText), so the value means the same in a URL, a header, a
// JSON body (where it becomes a number) and a bound SQL parameter. The query
// editor uses the same pattern (isNumberText in src/shared/manifest.ts).
var jsonNumber = regexp.MustCompile(`^-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?$`)

// TrimNumberText trims the JSON whitespace (space, tab, CR and LF) around a
// number's text, as isBlank does; Unicode spaces count as text.
func TrimNumberText(s string) string {
	return strings.Trim(s, " \t\r\n")
}

// IsNumberText reports whether s, trimmed by TrimNumberText, is a JSON number.
func IsNumberText(s string) bool {
	return jsonNumber.MatchString(TrimNumberText(s))
}

// maxQuotedValue bounds how much of a refused value an error repeats.
const maxQuotedValue = 64

// CheckValue reports whether a value fits the input's type (MAN-FR-19): every
// value of a number input is a number, and every value of a select or
// multiselect input that declares options is one of them. The error reads
// after the input's name ("must be a number, not ..."). A list is checked
// value by value. Empty values pass: whether a value is needed is the
// required check's job (MAN-FR-03, MAN-FR-07).
//
// checkOptions is false for a param whose value came from a dashboard
// variable: its values are only known when the dashboard runs, so options
// are an editor aid there, not an allow-list. Numbers are always checked.
func (in *Input) CheckValue(value any, checkOptions bool) error {
	for _, v := range valueTexts(value) {
		if err := in.checkText(v, checkOptions); err != nil {
			return err
		}
	}
	return nil
}

func (in *Input) checkText(v string, checkOptions bool) error {
	switch in.TypeOrDefault() {
	case InputNumber:
		if !IsNumberText(v) {
			return fmt.Errorf("must be a number, not %s", quote(shorten(v)))
		}
	case InputSelect, InputMultiSelect:
		if checkOptions && len(in.Options) > 0 && !slices.Contains(in.Options, v) {
			return fmt.Errorf("must be one of the options, not %s", quote(shorten(v)))
		}
	}
	return nil
}

// valueTexts lists the non-empty values of a param or field as text.
func valueTexts(value any) []string {
	var out []string
	for _, v := range defaultValues(value) {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// shorten keeps an error readable when a refused value is long.
func shorten(s string) string {
	if utf8.RuneCountInString(s) <= maxQuotedValue {
		return s
	}
	return string([]rune(s)[:maxQuotedValue]) + "…"
}
