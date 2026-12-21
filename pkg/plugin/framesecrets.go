package plugin

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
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
	redactable []string
	short      []string
}

// frameRedactor collects the connection's secrets and the credential forms
// the plugin sends.
func (d *Datasource) frameRedactor() frameRedactor {
	var r frameRedactor
	for _, v := range append(d.secrets(), d.sentCredentials()...) {
		switch {
		case v == "":
		case len(v) < minRedactableLen:
			r.short = append(r.short, v)
		default:
			r.redactable = append(r.redactable, v)
		}
	}
	return r
}

// apply redacts field names, label keys and values, and every string and
// JSON value of frame in place. It adds a warning notice when it withheld a
// value.
func (r frameRedactor) apply(frame *data.Frame) {
	if frame == nil || (len(r.redactable) == 0 && len(r.short) == 0) {
		return
	}
	withheld := false
	for _, f := range frame.Fields {
		withheld = r.field(f) || withheld
	}
	if withheld {
		frame.AppendNotices(data.Notice{Severity: data.NoticeSeverityWarning, Text: withheldValueNotice})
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
	if containsAnyForm(s, r.short) {
		return masked, true
	}
	return redactValues(s, r.redactable), false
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

// containsAnyForm reports whether s contains any of values raw or in an
// encoding a request carries it in (the forms redactValues replaces).
func containsAnyForm(s string, values []string) bool {
	for _, v := range values {
		for _, form := range []string{v, url.QueryEscape(v), url.PathEscape(v), manifest.EscapeJSONString(v)} {
			if strings.Contains(s, form) {
				return true
			}
		}
	}
	return false
}
