package manifest

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCheckSecretPositionFailsClosed(t *testing.T) {
	m := &Manifest{Connection: Connection{Fields: []Input{
		{Key: "plain", Placement: &Placement{Headers: []string{"X-K"}}},
		{Key: "secret", Type: InputSecret, Placement: &Placement{Headers: []string{"X-K", "Authorization", "X-API-Key"}}},
	}}, Auth: Auth{Types: []string{AuthAPIKey}}}
	header := func(name string) Position { return Position{Kind: PositionHeader, Name: name} }
	tests := []struct {
		name string
		key  string
		pos  Position
		ok   bool
	}{
		{"listed header", "secret", header("x-k"), true},
		{"zero position", "secret", Position{}, false},
		{"field that isn't secret", "plain", header("X-K"), false},
		{"unknown field", "missing", header("X-K"), false},
		{"Authorization, though listed", "secret", header("authorization"), false},
		{"API key header, though listed", "secret", header("x-api-key"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := m.CheckSecretPosition(tt.key, tt.pos); (err == nil) != tt.ok {
				t.Fatalf("CheckSecretPosition() = %v, want allowed %v", err, tt.ok)
			}
		})
	}
}

// ParseStored skips only the placement rules.
func TestParseStoredKeepsTheOtherRules(t *testing.T) {
	const misplaced = `{"name":"m","connection":{"fields":[{"key":"k","type":"secret"}]},"queries":[{"id":"a","request":{"path":"/${config.k}"}}]}`
	if _, err := Parse(misplaced); err == nil {
		t.Error("Parse() accepted a secret in the path")
	}
	if _, err := ParseStored(misplaced); err != nil {
		t.Errorf("ParseStored() error = %v", err)
	}
	if _, err := ParseStored(strings.Replace(misplaced, "config.k", "config.x", 1)); err == nil {
		t.Error("ParseStored() accepted an unknown reference")
	}
}

// FuzzSecretPositions checks that a manifest Parse accepts never has a
// reference to its secret in the path, and only in the listed header.
func FuzzSecretPositions(f *testing.F) {
	f.Add("/a/${config.k}", "X-K", "${config.k}")
	f.Add("/a", "x-k", "Bearer ${config.k}")
	f.Add("/a", "X-Other", "${config.k}${__from}")
	f.Add("/${config.k", "X-K", "$${config.k}")
	f.Fuzz(func(t *testing.T, path, header, value string) {
		raw, err := json.Marshal(map[string]any{
			"name":       "m",
			"connection": map[string]any{"fields": []any{map[string]any{"key": "k", "type": "secret", "placement": map[string]any{"headers": []string{"X-K"}}}}},
			"queries":    []any{map[string]any{"id": "a", "request": map[string]any{"path": path, "headers": map[string]string{header: value}}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		m, err := Parse(string(raw))
		if err != nil {
			return
		}
		r := m.Queries[0].Request
		if strings.Contains(r.Path, "${config.k}") {
			t.Fatalf("Parse() accepted a secret in the path %q", r.Path)
		}
		for name, v := range r.Headers {
			if strings.Contains(v, "${config.k}") && !strings.EqualFold(name, "X-K") {
				t.Fatalf("Parse() accepted a secret in header %q", name)
			}
		}
	})
}
