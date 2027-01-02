package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

// vars is everything a request template can reference.
type vars struct {
	params   map[string]any
	settings *models.PluginSettings
	manifest *manifest.Manifest
	// query declares the params' types; nil for the health request.
	query    *manifest.QueryType
	from, to time.Time
	// used notes the credentials the request or statement reads. Without one,
	// reading a secret fails.
	used *models.UsedSet
}

// lookup returns a reference's value as text, for the given position of the
// request.
func (v vars) lookup(name string, pos manifest.Position) (string, error) {
	switch name {
	case "__from":
		return v.from.UTC().Format(time.RFC3339), nil
	case "__to":
		return v.to.UTC().Format(time.RFC3339), nil
	case "__from:ms":
		return strconv.FormatInt(v.from.UnixMilli(), 10), nil
	case "__to:ms":
		return strconv.FormatInt(v.to.UnixMilli(), 10), nil
	}
	if key, ok := strings.CutPrefix(name, "config."); ok {
		x, err := v.configValue(key, pos)
		return stringify(x), err
	}
	return stringify(v.params[name]), nil
}

// render fills in a template that lands at pos. It fails on the first
// reference that may not be used there (AUTH-FR-11).
func (v vars) render(tmpl string, pos manifest.Position, escape func(string) string) (string, error) {
	var failed error
	out := manifest.Placeholder.ReplaceAllStringFunc(tmpl, func(m string) string {
		s, err := v.lookup(m[2:len(m)-1], pos)
		if err != nil && failed == nil {
			failed = err
		}
		if escape != nil {
			return escape(s)
		}
		return s
	})
	if failed != nil {
		return "", failed
	}
	return out, nil
}

// value returns a reference's value for a whole JSON value in a request body
// (SEC-FR-10): epoch milliseconds are numbers, number inputs given as numeric
// text are numbers, everything else keeps its type. A reference with no value
// is null.
func (v vars) value(name string, pos manifest.Position) (any, error) {
	switch name {
	case "__from:ms":
		return v.from.UnixMilli(), nil
	case "__to:ms":
		return v.to.UnixMilli(), nil
	case "__from", "__to":
		return v.lookup(name, pos)
	}
	if key, ok := strings.CutPrefix(name, "config."); ok {
		x, err := v.configValue(key, pos)
		if err != nil {
			return nil, err
		}
		return typed(inputType(v.connectionFields(), key), x), nil
	}
	return typed(inputType(v.queryParams(), name), v.params[name]), nil
}

func (v vars) connectionFields() []manifest.Input {
	if v.manifest == nil {
		return nil
	}
	return v.manifest.Connection.Fields
}

func (v vars) queryParams() []manifest.Input {
	if v.query == nil {
		return nil
	}
	return v.query.Params
}

func inputType(inputs []manifest.Input, key string) string {
	for _, in := range inputs {
		if in.Key == key {
			return in.Type
		}
	}
	return ""
}

// typed turns the numeric text of a number input into a JSON number; any
// other value is returned as it is.
func typed(kind string, x any) any {
	s, ok := x.(string)
	if !ok || kind != "number" {
		return x
	}
	if manifest.IsNumberText(s) {
		return json.Number(manifest.TrimNumberText(s))
	}
	return x
}

// renderBody renders a JSON body template by position (SEC-FR-10).
func (v vars) renderBody(r *manifest.Request) (string, error) {
	pos := r.BodyPosition()
	value := func(ref string) (any, error) { return v.value(ref, pos) }
	body, err := manifest.RenderJSONBody(r.Body, value, stringify)
	if errors.Is(err, manifest.ErrBodyTemplate) {
		return "", fmt.Errorf("request %w", err)
	}
	return body, err
}

// stringify turns a param value into text; multi-value params become a comma list.
func stringify(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case json.Number:
		return string(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	case []any:
		parts := make([]string, 0, len(t))
		for _, x := range t {
			if s := stringify(x); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ",")
	default:
		b, _ := json.Marshal(t)
		return string(b)
	}
}

// buildRequest renders a request template against the connection's base URL and auth.
func buildRequest(ctx context.Context, m *manifest.Manifest, r *manifest.Request, v vars) (*http.Request, error) {
	v.manifest = m
	creds := &requestCredentials{}
	v.used = &creds.used
	ctx = withRequestCredentials(ctx, creds)
	if err := checkAuthType(m, v.settings.AuthType); err != nil {
		return nil, err
	}
	if err := checkConnectionFields(m, v); err != nil {
		return nil, err
	}
	if err := manifest.CheckMethod(r.Method); err != nil {
		return nil, err
	}
	u, err := requestURL(m, r, v)
	if err != nil {
		return nil, err
	}
	var body io.Reader
	if r.Body != "" {
		rendered, err := v.renderBody(r)
		if err != nil {
			return nil, err
		}
		body = strings.NewReader(rendered)
	}
	req, err := http.NewRequestWithContext(ctx, r.MethodOrDefault(), u.String(), body)
	if err != nil {
		return nil, fmt.Errorf("could not create the request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if r.Body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, tmpl := range r.Headers {
		if err := manifest.CheckHeader(k); err != nil {
			return nil, err
		}
		value, err := v.render(tmpl, manifest.Position{Kind: manifest.PositionHeader, Name: k}, nil)
		if err != nil {
			return nil, err
		}
		if err := creds.setHeader(req, authorizationFromTemplate, k, value); err != nil {
			return nil, err
		}
	}
	if err := setAuth(req, m, v, creds); err != nil {
		return nil, err
	}
	return req, nil
}

// requestURL builds the full request URL: base URL, path and query.
func requestURL(m *manifest.Manifest, r *manifest.Request, v vars) (*url.URL, error) {
	base, err := baseURL(m, v)
	if err != nil {
		return nil, err
	}
	path, err := renderPath(r.Path, v)
	if err != nil {
		return nil, err
	}
	u, err := joinPath(base, path)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	for k, tmpl := range r.Query {
		if err := addQueryValue(q, k, tmpl, v); err != nil {
			return nil, err
		}
	}
	if v.settings.AuthType == manifest.AuthAPIKey && m.Auth.APIKeyInQuery() {
		key, err := v.settings.APIKey.Use(v.used, models.QueryPosition(m.Auth.APIKeyName()))
		if err != nil {
			return nil, err
		}
		q.Set(m.Auth.APIKeyName(), key)
	}
	u.RawQuery = q.Encode()
	return u, nil
}

// addQueryValue renders one query parameter. A value that is exactly one
// multi-value param is sent as a repeated parameter: ?id=1&id=2. Anything else
// is rendered as text; empty values are left out.
func addQueryValue(q url.Values, key, tmpl string, v vars) error {
	if m := manifest.Placeholder.FindStringSubmatch(tmpl); m != nil && m[0] == tmpl {
		if list, ok := v.params[m[1]].([]any); ok {
			for _, x := range list {
				if s := stringify(x); s != "" {
					q.Add(key, s)
				}
			}
			return nil
		}
	}
	s, err := v.render(tmpl, manifest.Position{Kind: manifest.PositionQuery, Name: key}, nil)
	if s != "" {
		q.Set(key, s)
	}
	return err
}

// checkAuthType refuses an auth type the manifest doesn't offer (AUTH-FR-02):
// connections saved through the API or before the manifest changed can't send
// credentials the manifest's author didn't plan for.
func checkAuthType(m *manifest.Manifest, authType string) error {
	if m.AllowsAuth(authType) {
		return nil
	}
	return fmt.Errorf("auth type %q is not allowed by manifest %q (allowed: %s): change this connection's authentication",
		authType, m.Name, strings.Join(m.AllowedAuthTypes(), ", "))
}

// setAuth adds the connection's credentials. API keys in the query string are
// added by requestURL.
func setAuth(req *http.Request, m *manifest.Manifest, v vars, creds *requestCredentials) error {
	s := v.settings
	switch s.AuthType {
	case manifest.AuthBasic:
		password, err := s.Password.Use(v.used, models.PositionAuthorization)
		if err != nil {
			return err
		}
		return creds.setHeader(req, authorizationFromAuth, "Authorization", "Basic "+models.BasicCredential(s.Username, password))
	case manifest.AuthBearer:
		token, err := s.Token.Use(v.used, models.PositionAuthorization)
		if err != nil {
			return err
		}
		return creds.setHeader(req, authorizationFromAuth, "Authorization", "Bearer "+token)
	case manifest.AuthAPIKey:
		if m.Auth.APIKeyInQuery() {
			return nil
		}
		name := m.Auth.APIKeyName()
		key, err := s.APIKey.Use(v.used, models.HeaderPosition(name))
		if err != nil {
			return err
		}
		return creds.setHeader(req, authorizationFromAPIKey, name, key)
	default:
		return nil
	}
}

// toFrame maps a JSON response to a frame using the query type's frame mapping.
// Notices about the data, such as rounded numbers, are in the frame's meta.
// Numbers that guard withholds are null; columns are typed before that, so a
// withheld number doesn't change its column's type.
func toFrame(name string, f manifest.Frame, body any, guard *numberGuard) (*data.Frame, error) {
	matched, err := manifest.Eval(f.Rows, body)
	if err != nil {
		return nil, err
	}
	if len(matched) == 1 {
		if arr, ok := matched[0].([]any); ok {
			matched = arr
		}
	}
	fields := f.Fields
	if len(fields) == 0 {
		fields = inferFields(matched)
	}
	if err := checkFrameSize(len(matched), len(fields)); err != nil {
		return nil, err
	}
	frame := data.NewFrame(name)
	var notices []data.Notice
	for _, fd := range fields {
		values := columnValues(fd, matched)
		guard.values(fd, values)
		field, notice := column(fd, values)
		frame.Fields = append(frame.Fields, field)
		if notice != nil {
			notices = append(notices, *notice)
		}
	}
	if len(notices) > 0 {
		frame.SetMeta(&data.FrameMeta{Notices: notices})
	}
	return frame, nil
}

// maxFrameColumns and maxFrameCells bound a frame before its columns are
// allocated (HTTP-NFR-07). Every column holds one cell per row, also for rows
// without the value, so a small sparse response could otherwise need far more
// memory than its size suggests.
const (
	maxFrameColumns = 10_000
	maxFrameCells   = 5_000_000
)

// checkFrameSize refuses a frame over the column or cell limit.
func checkFrameSize(rows, columns int) error {
	if columns > maxFrameColumns {
		return fmt.Errorf("the response maps to %d columns, the limit is %d: list the columns you need in the query's frame.fields", columns, maxFrameColumns)
	}
	if columns > 0 && rows > maxFrameCells/columns {
		return fmt.Errorf("the response maps to %d rows × %d columns, the limit is %d cells: list fewer columns in the query's frame.fields or request fewer rows", rows, columns, maxFrameCells)
	}
	return nil
}

// inferFields builds one column per key of the first object row.
func inferFields(rows []any) []manifest.Field {
	if len(rows) == 0 {
		return nil
	}
	first, ok := rows[0].(map[string]any)
	if !ok {
		return []manifest.Field{{Name: "value", Path: "$", Type: kindOf(rows[0])}}
	}
	keys := make([]string, 0, len(first))
	for k := range first {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]manifest.Field, 0, len(keys))
	for _, k := range keys {
		out = append(out, manifest.Field{Name: k, Path: "$['" + k + "']", Type: kindOf(first[k])})
	}
	return out
}

func kindOf(v any) string {
	switch t := v.(type) {
	case json.Number:
		return numberKindOf(t)
	case float64:
		return "number"
	case bool:
		return "boolean"
	default:
		return "string"
	}
}

// columnValues reads a field's value from every row.
func columnValues(fd manifest.Field, rows []any) []any {
	values := make([]any, len(rows))
	for i, r := range rows {
		values[i] = manifest.EvalOne(fd.Path, r)
	}
	return values
}

// column builds one field of the frame, with a notice when a number field's
// precision needs the reader's attention (HTTP-FR-13).
func column(fd manifest.Field, values []any) (*data.Field, *data.Notice) {
	switch fd.Type {
	case "number":
		return numberColumn(fd, values)
	case "time":
		vals := make([]*time.Time, len(values))
		for i, v := range values {
			vals[i] = parseTimeIn(v, fd.Unit)
		}
		return data.NewField(fd.Name, nil, vals), nil
	case "boolean":
		vals := make([]*bool, len(values))
		for i, v := range values {
			if b, ok := v.(bool); ok {
				vals[i] = &b
			}
		}
		return data.NewField(fd.Name, nil, vals), nil
	default:
		vals := make([]*string, len(values))
		for i, v := range values {
			if v != nil {
				s := stringify(v)
				vals[i] = &s
			}
		}
		return data.NewField(fd.Name, nil, vals), nil
	}
}
