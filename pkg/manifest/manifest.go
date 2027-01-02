// Package manifest is the minimal composable datasource manifest: connection
// fields (rendered as the config form), supported auth types, and query types
// (rendered as the query builder) with an HTTP request and a frame mapping.
package manifest

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Manifest describes one API.
type Manifest struct {
	// Version is the format version (MAN-FR-16); Parse migrates older manifests
	// and sets it to SchemaVersion. It is decoded as a JSON number (1 and 1.0
	// are the same version) and the schema requires a whole number.
	Version *float64 `json:"schemaVersion,omitempty"`
	// Kind selects the runtime: http or sql (MAN-FR-15).
	Kind string `json:"kind,omitempty"`
	// Driver is the database a sql manifest talks to (SQL-FR-01); http
	// manifests have none.
	Driver      string      `json:"driver,omitempty"`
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
	// Placement is where a secret connection field may be sent (AUTH-FR-10).
	Placement *Placement `json:"placement,omitempty"`
}

// QueryType is one operation offered in the query builder. An http query
// describes a Request; a sql query a SQL statement template (SQL-FR-01).
type QueryType struct {
	ID      string   `json:"id"`
	Label   string   `json:"label,omitempty"`
	Params  []Input  `json:"params,omitempty"`
	Request *Request `json:"request,omitempty"`
	SQL     string   `json:"sql,omitempty"`
	// Format shapes a sql query's result (SQL-FR-06): table (default) keeps
	// the rows as they are; time_series turns long rows into one series per
	// combination of text columns.
	Format string `json:"format,omitempty"`
	Frame  Frame  `json:"frame,omitempty"`
}

// Result formats of a sql query (SQL-FR-06), named as in Grafana's SQL
// datasources.
const (
	FormatTable      = "table"
	FormatTimeSeries = "time_series"
)

// ResultFormat returns the query's format: table unless it declares one.
func (q *QueryType) ResultFormat() string {
	if q.Format == "" {
		return FormatTable
	}
	return q.Format
}

// HTTPRequest returns the query's request template. An http query without one
// calls the base URL with GET.
func (q *QueryType) HTTPRequest() *Request {
	if q.Request == nil {
		return &Request{}
	}
	return q.Request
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
	// Unit is the epoch unit of a time field's numbers: s, ms, us or ns
	// (HTTP-FR-11). Empty means detected from the value (HTTP-FR-09).
	Unit string `json:"unit,omitempty"`
}

// Parse decodes a manifest, migrates it to the current schema version and
// validates it. The TypeScript validator in src/shared/manifest.ts applies the
// same steps in the same order and words every error the same way (MAN-NFR-02):
//
//  1. the text is not empty, within MaxBytes and valid JSON;
//  2. its shape matches the JSON Schema: no value of the wrong type and no
//     unknown property, so the rules below can read it;
//  3. the rules, which name problems in manifest terms;
//  4. every other schema violation (MAN-FR-10).
func Parse(raw string) (*Manifest, error) {
	return parse(raw, (*Manifest).validatePlacements, (*Manifest).validateSecretPositions, (*Manifest).validateAuthorizationHeader)
}

// ParseStored reads a published revision like Parse, without the rules about
// where secrets go (AUTH-FR-11) and who sets the Authorization header
// (AUTH-BIND-12). A revision published before those rules keeps loading: the
// runtime refuses only the requests that break them.
func ParseStored(raw string) (*Manifest, error) {
	return parse(raw)
}

// parse applies the steps of Parse; publishRules run after the other rules.
func parse(raw string, publishRules ...func(*Manifest) error) (*Manifest, error) {
	if isBlank(raw) {
		return nil, errors.New("manifest is empty")
	}
	if err := checkSize(raw); err != nil {
		return nil, err
	}
	report, err := checkSchema(raw)
	if err != nil {
		return nil, err
	}
	if err := schemaError(report.shape); err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, decodeError(err)
	}
	if err := m.validateRules(); err != nil {
		return nil, err
	}
	for _, rule := range publishRules {
		if err := rule(&m); err != nil {
			return nil, err
		}
	}
	if err := schemaError(report.other); err != nil {
		return nil, err
	}
	return &m, nil
}

// validateRules migrates a decoded manifest and applies every rule, in the
// order validateRules in src/shared/manifest.ts applies them.
func (m *Manifest) validateRules() error {
	checks := []func() error{
		m.migrate,
		m.validateFormat,
		m.validateQueryIDs,
		m.validateKind,
		m.validateURL,
		m.validateRequests,
		m.validateAuth,
		m.validateInputs,
		m.validateReferences,
		m.validateFrames,
	}
	for _, check := range checks {
		if err := check(); err != nil {
			return err
		}
	}
	return nil
}

// validateQueryIDs checks there is at least one query and every query has a
// unique id (MAN-FR-06).
func (m *Manifest) validateQueryIDs() error {
	if len(m.Queries) == 0 {
		return errors.New("manifest has no queries: add at least one to queries")
	}
	seen := make(map[string]bool, len(m.Queries))
	for _, q := range m.Queries {
		if q.ID == "" {
			return errors.New("every query needs an id")
		}
		if seen[q.ID] {
			return fmt.Errorf("query id %s is used twice", quote(q.ID))
		}
		seen[q.ID] = true
	}
	return nil
}

// validateURL checks the base URL source (MAN-FR-02).
func (m *Manifest) validateURL() error {
	switch m.URLType() {
	case "input":
		return nil
	case "static", "template":
		if m.URL.Value == "" {
			return fmt.Errorf("url.value is required when url.type is %s", quote(m.URL.Type))
		}
		return nil
	default:
		return errors.New("url.type must be input, static or template")
	}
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
