package plugin

import (
	"encoding/json"

	"github.com/grafana/grafana-plugin-sdk-go/data"
)

// withheldValueNotice tells the user why some values of a frame read ***:
// they contained a secret too short to cut out of them (AUTH-NFR-07).
const withheldValueNotice = "Some values were withheld because they contain a secret of this connection " +
	"that is shorter than 3 characters; use a longer secret to see them."

// maskedJSON replaces a withheld JSON value; it stays valid JSON.
var maskedJSON = json.RawMessage(`"***"`)

// frameRedactor hides a connection's secrets in the data an upstream
// returns, which can echo the request (AUTH-NFR-07). Secrets long enough to
// find are cut out of the values; a value that contains a shorter one is
// withheld whole, since cutting a 1 or 2 byte secret out of it would garble
// it without making it safe.
type frameRedactor struct {
	redactable []string // the forms of the secrets that are cut out
	short      []string // the forms of the secrets that withhold a value
	// numbers withholds numbers that contain a digit-only secret (AUTH-NFR-08).
	numbers *numberGuard
}

// frameRedactor hides the connection's secrets and the credential forms the
// plugin sends.
func (d *Datasource) frameRedactor() frameRedactor {
	return newFrameRedactor(d.credentials())
}

func newFrameRedactor(secrets []string) frameRedactor {
	var redactable, short []string
	for _, v := range secrets {
		if len(v) < minRedactableLen {
			short = append(short, v)
		} else {
			redactable = append(redactable, v)
		}
	}
	return frameRedactor{
		redactable: secretForms(redactable),
		short:      secretForms(short),
		numbers:    &numberGuard{secrets: newNumberSecrets(secrets)},
	}
}

// apply redacts field names, label keys and values, notices, and every string,
// JSON and number value of frame in place. It adds a warning notice when it
// withheld a value, or when its number guard did so before.
func (r frameRedactor) apply(frame *data.Frame) {
	if frame == nil || (len(r.redactable) == 0 && len(r.short) == 0) {
		return
	}
	r.notices(frame)
	withheld := false
	for i, f := range frame.Fields {
		withheld = r.field(f) || withheld
		frame.Fields[i] = r.numbers.field(f)
	}
	if withheld {
		frame.AppendNotices(data.Notice{Severity: data.NoticeSeverityWarning, Text: withheldValueNotice})
	}
	if r.numbers.withheld {
		frame.AppendNotices(data.Notice{Severity: data.NoticeSeverityWarning, Text: withheldNumberNotice})
	}
}

// notices redacts the frame's notices, which name columns, and columns can be
// named after an echoed secret (AUTH-NFR-09). A notice that contains a short
// secret keeps its severity but not its text.
func (r frameRedactor) notices(frame *data.Frame) {
	if frame.Meta == nil {
		return
	}
	for i := range frame.Meta.Notices {
		n := &frame.Meta.Notices[i]
		text, withheld := r.text(n.Text)
		if withheld {
			text = withheldMessage
		}
		n.Text = text
	}
}

// field redacts one field and reports whether it withheld anything.
func (r frameRedactor) field(f *data.Field) bool {
	var withheld bool
	f.Name, withheld = r.text(f.Name)
	if len(f.Labels) > 0 {
		labels := make(data.Labels, len(f.Labels))
		for k, v := range f.Labels {
			key, wk := r.text(k)
			val, wv := r.text(v)
			labels[key] = val
			withheld = withheld || wk || wv
		}
		f.Labels = labels
	}
	if t := f.Type(); t.NonNullableType() == data.FieldTypeString || t.JSON() {
		for i := 0; i < f.Len(); i++ {
			withheld = r.value(f, i) || withheld
		}
	}
	return withheld
}

// value redacts the value at row i of a string or JSON field.
func (r frameRedactor) value(f *data.Field, i int) bool {
	switch v := f.At(i).(type) {
	case string:
		s, withheld := r.text(v)
		f.Set(i, s)
		return withheld
	case *string:
		if v == nil {
			return false
		}
		s, withheld := r.text(*v)
		f.Set(i, &s)
		return withheld
	case json.RawMessage:
		j, withheld := r.json(v)
		f.Set(i, j)
		return withheld
	case *json.RawMessage:
		if v == nil {
			return false
		}
		j, withheld := r.json(*v)
		f.Set(i, &j)
		return withheld
	}
	return false
}

// text returns s with the redactable secrets replaced by ***, or *** alone
// when s contains a short secret; the bool reports the latter.
func (r frameRedactor) text(s string) (string, bool) {
	if containsForm(s, r.short) {
		return masked, true
	}
	return maskForms(s, r.redactable), false
}

// json is text for a raw JSON value; a withheld value becomes the JSON
// string "***". Secrets are cut out of string tokens in their escaped form;
// a value that is no longer valid JSON afterwards (a secret cut out of a
// number or a key's syntax) is replaced whole, so panels can still parse it.
func (r frameRedactor) json(j json.RawMessage) (json.RawMessage, bool) {
	s, withheld := r.text(string(j))
	if withheld {
		return maskedJSON, true
	}
	if s != string(j) && !json.Valid([]byte(s)) {
		return maskedJSON, false
	}
	return json.RawMessage(s), false
}
