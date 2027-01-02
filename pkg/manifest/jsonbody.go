package manifest

import (
	"encoding/json"
	"errors"
	"strings"
)

// A JSON request body is rendered by position, never as plain text
// (SEC-FR-10): a reference inside a JSON string is JSON-string escaped, and a
// reference that is a whole value is serialised as a JSON value. A value can
// therefore never close a string or add a field.

// ErrBodyTemplate is reported for a body template that isn't JSON with each
// reference inside a string or used as a whole value.
var ErrBodyTemplate = errors.New("body must be JSON with each ${...} inside a string or used as a whole value")

// BodyPart is one piece of a JSON body template: literal text, or a
// reference with the position it appears in.
type BodyPart struct {
	Literal  string
	Ref      string
	InString bool
}

// SplitJSONBody splits a body template into literal text and references,
// noting for each reference whether it sits inside a JSON string. A
// reference right after a backslash inside a string is refused: its first
// character would be taken as an escape.
func SplitJSONBody(tmpl string) ([]BodyPart, error) {
	var (
		parts []BodyPart
		state jsonScanState
		last  int
	)
	for _, loc := range Placeholder.FindAllStringSubmatchIndex(tmpl, -1) {
		literal := tmpl[last:loc[0]]
		state.scan(literal)
		if state.escaped {
			return nil, ErrBodyTemplate
		}
		if literal != "" {
			parts = append(parts, BodyPart{Literal: literal})
		}
		parts = append(parts, BodyPart{Ref: tmpl[loc[2]:loc[3]], InString: state.inString})
		last = loc[1]
	}
	if last < len(tmpl) {
		parts = append(parts, BodyPart{Literal: tmpl[last:]})
	}
	return parts, nil
}

// jsonScanState follows string literals through a JSON text.
type jsonScanState struct {
	inString bool
	escaped  bool
}

func (s *jsonScanState) scan(text string) {
	for i := 0; i < len(text); i++ {
		switch {
		case s.escaped:
			s.escaped = false
		case s.inString && text[i] == '\\':
			s.escaped = true
		case text[i] == '"':
			s.inString = !s.inString
		}
	}
}

// RenderJSONBody renders a body template. value returns a reference's value;
// it is JSON-string escaped inside a string and serialised as JSON elsewhere.
// an error from it stops the rendering and is returned as it is. text turns a
// value into the text used inside a string. The template itself
// is checked as Parse checks it, so a manifest stored before SEC-FR-10 can't
// put a value in an unsafe position, and the result must be valid JSON.
func RenderJSONBody(tmpl string, value func(ref string) (any, error), text func(v any) string) (string, error) {
	parts, err := SplitJSONBody(tmpl)
	if err != nil {
		return "", err
	}
	var out, probe strings.Builder
	for _, p := range parts {
		if p.Ref == "" {
			out.WriteString(p.Literal)
			probe.WriteString(p.Literal)
			continue
		}
		v, err := value(p.Ref)
		if err != nil {
			return "", err
		}
		if p.InString {
			out.WriteString(EscapeJSONString(text(v)))
			continue
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return "", ErrBodyTemplate
		}
		out.Write(raw)
		probe.WriteString("null")
	}
	if !json.Valid([]byte(probe.String())) || !json.Valid([]byte(out.String())) {
		return "", ErrBodyTemplate
	}
	return out.String(), nil
}

// EscapeJSONString returns s escaped for use inside a JSON string, without
// the surrounding quotes.
func EscapeJSONString(s string) string {
	raw, _ := json.Marshal(s) // a string always marshals
	return string(raw[1 : len(raw)-1])
}

// checkBodyTemplate refuses a body template the runtime couldn't render
// safely: with each reference inside a string removed and each other
// reference replaced by null, it must be valid JSON.
func checkBodyTemplate(tmpl string) error {
	if tmpl == "" {
		return nil
	}
	_, err := RenderJSONBody(tmpl, func(string) (any, error) { return nil, nil }, func(any) string { return "" })
	return err
}
