package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

var placeholder = regexp.MustCompile(`\$\{([^}]+)\}`)

// vars is everything a request template can reference.
type vars struct {
	params   map[string]any
	settings *models.PluginSettings
	manifest *manifest.Manifest
	from, to time.Time
}

func (v vars) lookup(name string) string {
	switch name {
	case "__from":
		return v.from.UTC().Format(time.RFC3339)
	case "__to":
		return v.to.UTC().Format(time.RFC3339)
	case "__from:ms":
		return strconv.FormatInt(v.from.UnixMilli(), 10)
	case "__to:ms":
		return strconv.FormatInt(v.to.UnixMilli(), 10)
	}
	if key, ok := strings.CutPrefix(name, "config."); ok {
		if s, ok := v.settings.SecretConfig[key]; ok && s != "" {
			return s
		}
		if s := stringify(v.settings.Config[key]); s != "" {
			return s
		}
		if v.manifest != nil {
			return v.manifest.FieldDefault(key)
		}
		return ""
	}
	return stringify(v.params[name])
}

func (v vars) render(tmpl string, escape func(string) string) string {
	return placeholder.ReplaceAllStringFunc(tmpl, func(m string) string {
		s := v.lookup(m[2 : len(m)-1])
		if escape != nil {
			return escape(s)
		}
		return s
	})
}

// stringify turns a param value into text; multi-value params become a comma list.
func stringify(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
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

// baseURL resolves the base URL from the manifest's URL type and the connection.
func baseURL(m *manifest.Manifest, v vars) (*url.URL, error) {
	raw := v.settings.URL
	switch m.URLType() {
	case "static":
		raw = m.URL.Value
	case "template":
		raw = v.render(m.URL.Value, nil)
	}
	base, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || base.Host == "" {
		if m.URLType() == "input" {
			return nil, fmt.Errorf("set the URL in this connection's settings")
		}
		return nil, fmt.Errorf("base URL %q is not valid: fill in the connection fields it uses", raw)
	}
	return base, nil
}

// buildRequest renders a request template against the connection's base URL and auth.
func buildRequest(ctx context.Context, m *manifest.Manifest, r *manifest.Request, v vars) (*http.Request, error) {
	v.manifest = m
	base, err := baseURL(m, v)
	if err != nil {
		return nil, err
	}
	u := *base
	u.Path = strings.TrimSuffix(base.Path, "/") + v.render(r.Path, url.PathEscape)
	q := u.Query()
	for k, tmpl := range r.Query {
		// A query value that is exactly one multi-value param is sent as a
		// repeated parameter: ?id=1&id=2. Anything else is rendered as text.
		if m := placeholder.FindStringSubmatch(tmpl); m != nil && m[0] == tmpl {
			if list, ok := v.params[m[1]].([]any); ok {
				for _, x := range list {
					if s := stringify(x); s != "" {
						q.Add(k, s)
					}
				}
				continue
			}
		}
		if s := v.render(tmpl, nil); s != "" {
			q.Set(k, s)
		}
	}

	auth := v.settings.AuthType
	if auth == "apiKey" && strings.EqualFold(m.Auth.APIKey.In, "query") {
		q.Set(apiKeyName(m), v.settings.APIKey)
	}
	u.RawQuery = q.Encode()

	method := strings.ToUpper(r.Method)
	if method == "" {
		method = http.MethodGet
	}
	var body io.Reader
	if r.Body != "" {
		body = strings.NewReader(v.render(r.Body, nil))
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if r.Body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, tmpl := range r.Headers {
		req.Header.Set(k, v.render(tmpl, nil))
	}
	switch auth {
	case "basic":
		req.SetBasicAuth(v.settings.Username, v.settings.Password)
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+v.settings.Token)
	case "apiKey":
		if !strings.EqualFold(m.Auth.APIKey.In, "query") {
			req.Header.Set(apiKeyName(m), v.settings.APIKey)
		}
	}
	return req, nil
}

func apiKeyName(m *manifest.Manifest) string {
	if m.Auth.APIKey.Name != "" {
		return m.Auth.APIKey.Name
	}
	if strings.EqualFold(m.Auth.APIKey.In, "query") {
		return "api_key"
	}
	return "X-API-Key"
}

// doJSON sends the request and decodes a JSON response.
func doJSON(client *http.Client, req *http.Request) (any, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg := strings.TrimSpace(string(b))
		if len(msg) > 200 {
			msg = msg[:200] + "…"
		}
		return nil, fmt.Errorf("%s returned %d: %s", req.URL.Host, resp.StatusCode, msg)
	}
	var out any
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("response is not JSON: %w", err)
	}
	return out, nil
}

// toFrame maps a JSON response to a frame using the query type's frame mapping.
func toFrame(name string, f manifest.Frame, body any) (*data.Frame, error) {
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
	frame := data.NewFrame(name)
	for _, fd := range fields {
		frame.Fields = append(frame.Fields, column(fd, matched))
	}
	return frame, nil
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
	switch v.(type) {
	case float64:
		return "number"
	case bool:
		return "boolean"
	default:
		return "string"
	}
}

func column(fd manifest.Field, rows []any) *data.Field {
	switch fd.Type {
	case "number":
		vals := make([]*float64, len(rows))
		for i, r := range rows {
			vals[i] = toFloat(manifest.EvalOne(fd.Path, r))
		}
		return data.NewField(fd.Name, nil, vals)
	case "time":
		vals := make([]*time.Time, len(rows))
		for i, r := range rows {
			vals[i] = toTime(manifest.EvalOne(fd.Path, r))
		}
		return data.NewField(fd.Name, nil, vals)
	case "boolean":
		vals := make([]*bool, len(rows))
		for i, r := range rows {
			if b, ok := manifest.EvalOne(fd.Path, r).(bool); ok {
				vals[i] = &b
			}
		}
		return data.NewField(fd.Name, nil, vals)
	default:
		vals := make([]*string, len(rows))
		for i, r := range rows {
			if x := manifest.EvalOne(fd.Path, r); x != nil {
				s := stringify(x)
				vals[i] = &s
			}
		}
		return data.NewField(fd.Name, nil, vals)
	}
}

func toFloat(v any) *float64 {
	switch t := v.(type) {
	case float64:
		return &t
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
			return &f
		}
	}
	return nil
}

func toTime(v any) *time.Time {
	switch t := v.(type) {
	case string:
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
			if ts, err := time.Parse(layout, t); err == nil {
				return &ts
			}
		}
	case float64:
		var ts time.Time
		if t >= 1e11 {
			ts = time.UnixMilli(int64(t)).UTC()
		} else {
			ts = time.Unix(int64(t), 0).UTC()
		}
		return &ts
	}
	return nil
}
