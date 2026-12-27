package manifest

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Placeholder matches a template reference such as ${param} or ${config.key}.
// The runtime renders templates with the same pattern.
var Placeholder = regexp.MustCompile(`\$\{([^}]+)\}`)

// configPrefix marks a reference to a connection field: ${config.key}.
const configPrefix = "config."

// builtinRefs are the references every request template may use: the
// dashboard time range as RFC 3339 or epoch milliseconds (MAN-FR-08).
var builtinRefs = []string{"__from", "__to", "__from:ms", "__to:ms"}

// References lists the names referenced by a template, in order of appearance.
func References(tmpl string) []string {
	matches := Placeholder.FindAllStringSubmatch(tmpl, -1)
	refs := make([]string, 0, len(matches))
	for _, m := range matches {
		refs = append(refs, m[1])
	}
	return refs
}

// scope is what a template may reference: connection fields, plus the params
// of one query and the built-in time range for request templates.
type scope struct {
	fields   map[string]bool
	params   map[string]bool
	builtins bool
}

// check reports the first reference in tmpl that the scope doesn't declare.
func (s scope) check(where, tmpl string) error {
	for _, ref := range References(tmpl) {
		if !s.declares(ref) {
			return fmt.Errorf("%s: unknown reference ${%s}: %s", where, ref, s.hint())
		}
	}
	return nil
}

func (s scope) declares(ref string) bool {
	if key, ok := strings.CutPrefix(ref, configPrefix); ok {
		return s.fields[key]
	}
	if s.builtins && slices.Contains(builtinRefs, ref) {
		return true
	}
	return s.params[ref]
}

func (s scope) hint() string {
	switch {
	case !s.builtins:
		return "only ${config.<key>} of a declared connection field can be used here"
	case s.params == nil:
		return "use ${config.<key>} of a declared connection field, ${__from}, ${__to}, ${__from:ms} or ${__to:ms}"
	default:
		return "declare it as a param of this query, or use ${config.<key>} of a declared connection field, ${__from}, ${__to}, ${__from:ms} or ${__to:ms}"
	}
}

// keySet returns the keys of a list of inputs.
func keySet(inputs []Input) map[string]bool {
	keys := make(map[string]bool, len(inputs))
	for i := range inputs {
		keys[inputs[i].Key] = true
	}
	return keys
}

// validateReferences checks that every template references only declared
// params, declared connection fields and the built-in time range (MAN-FR-12).
func (m *Manifest) validateReferences() error {
	fields := keySet(m.Connection.Fields)
	if err := m.validateURLReferences(scope{fields: fields}); err != nil {
		return err
	}
	if m.Health != nil {
		if err := checkRequestReferences("health", m.Health, scope{fields: fields, builtins: true}); err != nil {
			return err
		}
	}
	for i := range m.Queries {
		q := &m.Queries[i]
		s := scope{fields: fields, params: keySet(q.Params), builtins: true}
		if err := checkRequestReferences(fmt.Sprintf("query %s: request", quote(q.ID)), q.HTTPRequest(), s); err != nil {
			return err
		}
		if err := s.check(fmt.Sprintf("query %s: sql", quote(q.ID)), q.SQL); err != nil {
			return err
		}
	}
	return nil
}

// validateURLReferences checks url.value: a template base URL may only use
// connection fields, and other URL types are never rendered.
func (m *Manifest) validateURLReferences(s scope) error {
	switch m.URLType() {
	case "template":
		return s.check("url.value", m.URL.Value)
	case "static":
		if refs := References(m.URL.Value); len(refs) > 0 {
			return fmt.Errorf("url.value: ${%s} is only filled in when url.type is template", refs[0])
		}
	}
	return nil
}

// checkRequestReferences checks the rendered parts of a request. where names
// the request, e.g. health or query "a": request.
func checkRequestReferences(where string, r *Request, s scope) error {
	for _, t := range r.templates(where) {
		if err := s.check(t.where, t.text); err != nil {
			return err
		}
	}
	return nil
}

// template is one rendered part of a manifest: its text, where errors say it
// is and which part of the request it fills.
type template struct {
	where string
	text  string
	pos   Position
}

// templates lists everything the runtime renders, in the order the
// validators check it.
func (m *Manifest) templates() []template {
	var out []template
	if m.URLType() == "template" {
		out = append(out, template{where: "url.value", text: m.URL.Value, pos: Position{Kind: PositionBaseURL}})
	}
	if m.Health != nil {
		out = append(out, m.Health.templates("health")...)
	}
	for i := range m.Queries {
		q := &m.Queries[i]
		out = append(out, q.HTTPRequest().templates(fmt.Sprintf("query %s: request", quote(q.ID)))...)
		out = append(out, template{where: fmt.Sprintf("query %s: sql", quote(q.ID)), text: q.SQL, pos: Position{Kind: PositionSQL}})
	}
	return out
}

// templates lists the rendered parts of a request: the path, query values,
// header values and body. Query and header names are literal.
func (r *Request) templates(where string) []template {
	out := []template{{where: where + ".path", text: r.Path, pos: Position{Kind: PositionPath}}}
	out = append(out, mapTemplates(where+".query", r.Query, PositionQuery)...)
	out = append(out, mapTemplates(where+".headers", r.Headers, PositionHeader)...)
	return append(out, template{where: where + ".body", text: r.Body, pos: r.BodyPosition()})
}

// BodyPosition is the position of values in the request's body.
func (r *Request) BodyPosition() Position {
	return Position{Kind: PositionBody, Method: r.MethodOrDefault()}
}

// mapTemplates lists the values of a map in key order, so the same manifest
// always reports the same error.
func mapTemplates(where string, values map[string]string, kind PositionKind) []template {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]template, 0, len(names))
	for _, name := range names {
		out = append(out, template{where: where + "." + name, text: values[name], pos: Position{Kind: kind, Name: name}})
	}
	return out
}
