package manifest

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// Placement lists the request positions a secret connection field may fill
// (AUTH-FR-10). A secret without one can't be referenced at all, and no
// placement allows the base URL, the URL path or a header or query name.
type Placement struct {
	Headers []string `json:"headers,omitempty"` // names of request headers
	Query   []string `json:"query,omitempty"`   // names of query parameters
	Body    bool     `json:"body,omitempty"`    // the body of a POST request
	SQL     bool     `json:"sql,omitempty"`     // a bound parameter of a sql statement
}

// PositionKind is a part of a request or statement that a template fills.
type PositionKind int

// The parts a template can fill. The zero value is the base URL, where no
// secret is ever allowed.
const (
	PositionBaseURL PositionKind = iota
	PositionPath
	PositionQuery
	PositionHeader
	PositionBody
	PositionSQL
)

// Position is where a template's value lands.
type Position struct {
	Kind PositionKind
	// Name is the header's or query parameter's name.
	Name string
	// Method is the request's method, for the body.
	Method string
}

// String names the position in an error.
func (p Position) String() string {
	switch p.Kind {
	case PositionPath:
		return "the URL path"
	case PositionQuery:
		return "query parameter " + quote(p.Name)
	case PositionHeader:
		return "header " + quote(p.Name)
	case PositionBody:
		return "the request body"
	case PositionSQL:
		return "the SQL statement"
	default:
		return "the base URL"
	}
}

// names reports whether the placement lists the position.
func (p *Placement) names(pos Position) bool {
	if p == nil {
		return false
	}
	switch pos.Kind {
	case PositionQuery:
		return slices.Contains(p.Query, pos.Name)
	case PositionHeader:
		return slices.ContainsFunc(p.Headers, func(h string) bool { return strings.EqualFold(h, pos.Name) })
	case PositionBody:
		return p.Body
	case PositionSQL:
		return p.SQL
	default:
		return false
	}
}

// positions lists what the placement allows, in the order it is documented.
func (p *Placement) positions() []Position {
	if p == nil {
		return nil
	}
	var out []Position
	for _, name := range p.Headers {
		out = append(out, Position{Kind: PositionHeader, Name: name})
	}
	for _, name := range p.Query {
		out = append(out, Position{Kind: PositionQuery, Name: name})
	}
	if p.Body {
		out = append(out, Position{Kind: PositionBody})
	}
	if p.SQL {
		out = append(out, Position{Kind: PositionSQL})
	}
	return out
}

// CheckSecretPosition reports why the secret connection field key can't be
// used at pos. The validator calls it for every reference and the runtime
// before it hands out the value, so a revision published before the rule is
// refused too (AUTH-FR-11). The error names the field, never its value.
func (m *Manifest) CheckSecretPosition(key string, pos Position) error {
	placement := m.secretPlacement(key)
	if !placement.names(pos) || m.authOwns(pos) != "" {
		return fmt.Errorf(`secret field %s can't be used in %s: a secret goes only in a header, query value, POST body or SQL parameter listed in its "placement"`, quote(key), pos)
	}
	if pos.Kind == PositionBody && !strings.EqualFold(pos.Method, http.MethodPost) {
		return fmt.Errorf("secret field %s can't be used in the body of a GET request: set method to POST", quote(key))
	}
	return nil
}

// secretPlacement is the placement of a secret connection field; nil when
// the field declares none, isn't secret or doesn't exist.
func (m *Manifest) secretPlacement(key string) *Placement {
	for i := range m.Connection.Fields {
		if f := &m.Connection.Fields[i]; f.Key == key && f.Type == InputSecret {
			return f.Placement
		}
	}
	return nil
}

// authOwns says which part of the connection's authentication fills a header
// or query parameter, so a secret field can't; empty when none does.
func (m *Manifest) authOwns(pos Position) string {
	if pos.Kind == PositionHeader && (strings.EqualFold(pos.Name, "Authorization") || strings.EqualFold(pos.Name, "Proxy-Authorization")) {
		return "is set by the connection's authentication"
	}
	if !slices.Contains(m.Auth.Types, AuthAPIKey) {
		return ""
	}
	name, inQuery := m.Auth.APIKeyName(), m.Auth.APIKeyInQuery()
	if (pos.Kind == PositionQuery && inQuery && pos.Name == name) ||
		(pos.Kind == PositionHeader && !inQuery && strings.EqualFold(pos.Name, name)) {
		return "carries the connection's API key"
	}
	return ""
}

// validatePlacements checks what each connection field declares.
func (m *Manifest) validatePlacements() error {
	for i := range m.Connection.Fields {
		f := &m.Connection.Fields[i]
		if f.Placement == nil {
			continue
		}
		if err := m.validatePlacement(f); err != nil {
			return fmt.Errorf("connection.fields: %s: %w", quote(f.Key), err)
		}
	}
	return nil
}

func (m *Manifest) validatePlacement(f *Input) error {
	if f.Type != InputSecret {
		return errors.New("placement is only used by secret fields: remove it or set type to secret")
	}
	p := f.Placement
	if err := m.checkPlacementKind(p); err != nil {
		return err
	}
	for _, name := range p.Headers {
		if err := CheckHeader(name); err != nil {
			return fmt.Errorf("placement.headers: %w", err)
		}
		if owner := m.authOwns(Position{Kind: PositionHeader, Name: name}); owner != "" {
			return fmt.Errorf("placement.headers: header %s %s", quote(name), owner)
		}
	}
	for _, name := range p.Query {
		if name == "" {
			return errors.New("placement.query: query parameter names can't be empty")
		}
		if owner := m.authOwns(Position{Kind: PositionQuery, Name: name}); owner != "" {
			return fmt.Errorf("placement.query: query parameter %s %s", quote(name), owner)
		}
	}
	return nil
}

// checkPlacementKind refuses positions the manifest's kind doesn't have.
func (m *Manifest) checkPlacementKind(p *Placement) error {
	if m.Kind != KindSQL {
		if p.SQL {
			return errors.New("placement.sql is only used by sql manifests")
		}
		return nil
	}
	parts := []struct {
		name    string
		present bool
	}{{"headers", len(p.Headers) > 0}, {"query", len(p.Query) > 0}, {"body", p.Body}}
	for _, part := range parts {
		if part.present {
			return fmt.Errorf("placement.%s is only used by http manifests: a sql manifest's secrets go in placement.sql", part.name)
		}
	}
	return nil
}

// validateSecretPositions checks that templates use each secret field only
// where its placement allows (AUTH-FR-10). It runs after validateReferences,
// so every reference is declared.
func (m *Manifest) validateSecretPositions() error {
	secrets := map[string]bool{}
	for i := range m.Connection.Fields {
		if m.Connection.Fields[i].Type == InputSecret {
			secrets[m.Connection.Fields[i].Key] = true
		}
	}
	for _, t := range m.templates() {
		for _, ref := range References(t.text) {
			key, isField := strings.CutPrefix(ref, configPrefix)
			if !isField || !secrets[key] {
				continue
			}
			if err := m.CheckSecretPosition(key, t.pos); err != nil {
				return fmt.Errorf("%s: %w", t.where, err)
			}
		}
	}
	return nil
}
