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
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Connection  Connection  `json:"connection,omitempty"`
	Auth        Auth        `json:"auth,omitempty"`
	Health      *Request    `json:"health,omitempty"`
	Queries     []QueryType `json:"queries"`
}

// Connection lists extra config fields shown in the generated config form.
// Values are stored in jsonData.config, or secureJsonData for type "secret".
type Connection struct {
	Fields []Input `json:"fields,omitempty"`
}

// Auth lists the auth types an instance may choose: none, basic, apiKey.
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

// Parse decodes a manifest and checks the few things the runtime needs.
func Parse(raw string) (*Manifest, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("no manifest: pick a manifest version in this connection's settings (manifests are managed in the Entire app)")
	}
	var m Manifest
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, fmt.Errorf("manifest is not valid JSON: %w", err)
	}
	if len(m.Queries) == 0 {
		return nil, fmt.Errorf("manifest has no queries")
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
