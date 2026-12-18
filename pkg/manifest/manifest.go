// Package manifest is the minimal composable datasource manifest: connection
// fields (rendered as the config form), supported auth types, and query types
// (rendered as the query builder) with an HTTP request and a frame mapping.
package manifest

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Manifest describes one API.
type Manifest struct {
	// Version is the format version (MAN-FR-16); Parse migrates older manifests
	// and sets it to SchemaVersion.
	Version *int `json:"schemaVersion,omitempty"`
	// Kind selects the runtime: http or sql (MAN-FR-15).
	Kind        string      `json:"kind,omitempty"`
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	URL         *URL        `json:"url,omitempty"`
	Connection  Connection  `json:"connection,omitempty"`
	Auth        Auth        `json:"auth,omitempty"`
	Health      *Request    `json:"health,omitempty"`
	Queries     []QueryType `json:"queries"`
}

// URL says where the base URL comes from:
//   - "input" (default): each connection enters its own URL
//   - "static": always Value; connections only differ in credentials (e.g. a multi-tenant SaaS)
//   - "template": Value with ${config.key} parts that each connection fills in
//     (e.g. "https://${config.stack}.grafana.net"); empty parts use the field's default
type URL struct {
	Type        string `json:"type,omitempty"`
	Value       string `json:"value,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Description string `json:"description,omitempty"`
}

// URLType returns input, static or template.
func (m *Manifest) URLType() string {
	if m.URL == nil || m.URL.Type == "" {
		return "input"
	}
	return m.URL.Type
}

// FieldDefault returns the default of a connection field, as text.
func (m *Manifest) FieldDefault(key string) string {
	for _, f := range m.Connection.Fields {
		if f.Key == key && f.Default != nil {
			return fmt.Sprint(f.Default)
		}
	}
	return ""
}

// Connection lists extra config fields shown in the generated config form.
// Values are stored in jsonData.config, or secureJsonData for type "secret".
type Connection struct {
	Fields []Input `json:"fields,omitempty"`
}

// Auth lists the auth types an instance may choose: none, basic, bearer, apiKey.
type Auth struct {
	Types  []string `json:"types,omitempty"`
	APIKey struct {
		In   string `json:"in,omitempty"`   // header (default) or query
		Name string `json:"name,omitempty"` // header or query parameter name
	} `json:"apiKey,omitempty"`
}

// Input is a form field: a connection field or a query parameter.
type Input struct {
	Key         string   `json:"key"`
	Label       string   `json:"label,omitempty"`
	Type        string   `json:"type,omitempty"` // string, number, select, multiselect, secret
	Options     []string `json:"options,omitempty"`
	Default     any      `json:"default,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Description string   `json:"description,omitempty"`
	// Required inputs must have a value (or a default) before a query runs.
	Required bool `json:"required,omitempty"`
}

// QueryType is one operation offered in the query builder.
type QueryType struct {
	ID      string  `json:"id"`
	Label   string  `json:"label,omitempty"`
	Params  []Input `json:"params,omitempty"`
	Request Request `json:"request"`
	Frame   Frame   `json:"frame,omitempty"`
}

// Request is an HTTP request template. Strings may contain ${param},
// ${config.key}, ${__from} / ${__to} (ISO), and ${__from:ms} / ${__to:ms}.
type Request struct {
	Method  string            `json:"method,omitempty"`
	Path    string            `json:"path"`
	Query   map[string]string `json:"query,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
}

// Frame maps the JSON response to a data frame. With no fields, columns are
// inferred from the first row's keys.
type Frame struct {
	Rows   string  `json:"rows,omitempty"` // JSON path to the rows; default "$"
	Fields []Field `json:"fields,omitempty"`
}

// Field maps a path inside a row to a typed column.
type Field struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Type string `json:"type,omitempty"` // string (default), number, time, boolean
}

// Parse decodes a manifest, migrates it to the current schema version and
// validates it. The TypeScript validator in src/shared/manifest.ts applies the
// same rules (MAN-NFR-02).
func Parse(raw string) (*Manifest, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("no manifest: pick a manifest version in this connection's settings (manifests are managed in the Entire app)")
	}
	if err := checkSize(raw); err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, decodeError(err)
	}
	if err := m.migrate(); err != nil {
		return nil, err
	}
	if err := m.validateFormat(); err != nil {
		return nil, err
	}
	if len(m.Queries) == 0 {
		return nil, fmt.Errorf("manifest has no queries")
	}
	seen := make(map[string]bool, len(m.Queries))
	for _, q := range m.Queries {
		if q.ID == "" {
			return nil, fmt.Errorf("every query needs an id")
		}
		if seen[q.ID] {
			return nil, fmt.Errorf("query id %q is used twice", q.ID)
		}
		seen[q.ID] = true
	}
	switch m.URLType() {
	case "input":
	case "static", "template":
		if m.URL.Value == "" {
			return nil, fmt.Errorf("url.value is required for url type %q", m.URL.Type)
		}
	default:
		return nil, fmt.Errorf("url.type must be input, static or template")
	}
	if err := m.validateRequests(); err != nil {
		return nil, err
	}
	if err := m.validateAuth(); err != nil {
		return nil, err
	}
	if err := m.validateInputs(); err != nil {
		return nil, err
	}
	if err := m.validateReferences(); err != nil {
		return nil, err
	}
	// The schema runs last so the rules above, which name the problem in
	// manifest terms, report first; it catches what they don't (MAN-FR-10).
	if err := validateSchema(raw); err != nil {
		return nil, err
	}
	return &m, nil
}

// Query returns the query type with the given id.
func (m *Manifest) Query(id string) (*QueryType, bool) {
	for i := range m.Queries {
		if m.Queries[i].ID == id {
			return &m.Queries[i], true
		}
	}
	return nil, false
}
