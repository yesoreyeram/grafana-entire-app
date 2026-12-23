package manifest

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{name: "empty", raw: "  ", wantErr: "manifest is empty"},
		{name: "invalid JSON", raw: "{", wantErr: "not valid JSON"},
		{name: "no queries", raw: `{"queries":[]}`, wantErr: "no queries"},
		{name: "query without id", raw: `{"queries":[{"label":"x"}]}`, wantErr: "needs an id"},
		{name: "duplicate query id", raw: `{"queries":[{"id":"a"},{"id":"a"}]}`, wantErr: "used twice"},
		{name: "input URL by default", raw: `{"queries":[{"id":"a","request":{"path":"/a"}}]}`},
		{name: "static URL without value", raw: `{"url":{"type":"static"},"queries":[{"id":"a"}]}`, wantErr: "url.value is required"},
		{name: "template URL", raw: `{"url":{"type":"template","value":"https://${config.x}.io"},"connection":{"fields":[{"key":"x"}]},"queries":[{"id":"a"}]}`},
		{name: "param key names a connection field", raw: `{"queries":[{"id":"a","params":[{"key":"config.token"}]}]}`, wantErr: `key "config.token" is reserved`},
		{name: "param key names a built-in", raw: `{"queries":[{"id":"a","params":[{"key":"__from"}]}]}`, wantErr: `key "__from" is reserved`},
		{name: "param key with underscore", raw: `{"queries":[{"id":"a","params":[{"key":"_page"},{"key":"config"}]}]}`},
		{name: "unknown URL type", raw: `{"url":{"type":"ftp"},"queries":[{"id":"a"}]}`, wantErr: "url.type must be"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := Parse(tt.raw)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Parse() error = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse() unexpected error: %v", err)
			}
			if m == nil {
				t.Fatal("Parse() returned nil manifest")
			}
		})
	}
}

func TestManifestHelpers(t *testing.T) {
	m, err := Parse(`{
		"connection": {"fields": [{"key": "stack", "default": "play"}, {"key": "n", "default": 5}]},
		"queries": [{"id": "a"}, {"id": "b"}]
	}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.URLType(); got != "input" {
		t.Errorf("URLType() = %q, want input", got)
	}
	if got := m.FieldDefault("stack"); got != "play" {
		t.Errorf("FieldDefault(stack) = %q, want play", got)
	}
	if got := m.FieldDefault("n"); got != "5" {
		t.Errorf("FieldDefault(n) = %q, want 5", got)
	}
	if got := m.FieldDefault("missing"); got != "" {
		t.Errorf("FieldDefault(missing) = %q, want empty", got)
	}
	if q, ok := m.Query("b"); !ok || q.ID != "b" {
		t.Errorf("Query(b) = %v, %v", q, ok)
	}
	if _, ok := m.Query("zzz"); ok {
		t.Error("Query(zzz) found a query that does not exist")
	}
}

func TestInputTypeOrDefault(t *testing.T) {
	tests := []struct{ in, want string }{{"", InputString}, {InputNumber, InputNumber}, {InputSecret, InputSecret}}
	for _, tt := range tests {
		in := Input{Type: tt.in}
		if got := in.TypeOrDefault(); got != tt.want {
			t.Errorf("TypeOrDefault(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
