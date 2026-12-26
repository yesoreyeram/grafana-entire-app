package manifest

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// validationFixtures are shared with src/shared/manifest.test.ts so the Go and
// TypeScript validators give every manifest the same result, word for word
// (MAN-NFR-02).
type validationFixtures struct {
	Cases []validationCase `json:"cases"`
}

type validationCase struct {
	Name        string          `json:"name"`
	Manifest    json.RawMessage `json:"manifest"`
	Text        *string         `json:"text"`
	Error       string          `json:"error"`
	ErrorPrefix string          `json:"errorPrefix"`
}

// input is the text Parse gets: the raw text, or the manifest as compact JSON
// (as JSON.stringify sends it in the TypeScript test).
func (c validationCase) input(t *testing.T) string {
	if c.Text != nil {
		return *c.Text
	}
	var b bytes.Buffer
	if err := json.Compact(&b, c.Manifest); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestSharedValidationFixtures(t *testing.T) {
	raw, err := os.ReadFile("testdata/validation.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx validationFixtures
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	if len(fx.Cases) == 0 {
		t.Fatal("no fixtures")
	}
	for _, c := range fx.Cases {
		t.Run(c.Name, func(t *testing.T) {
			_, err := Parse(c.input(t))
			got := ""
			if err != nil {
				got = err.Error()
			}
			switch {
			case c.ErrorPrefix != "":
				if !strings.HasPrefix(got, c.ErrorPrefix) {
					t.Fatalf("Parse() error = %q, want prefix %q", got, c.ErrorPrefix)
				}
			case got != c.Error:
				t.Fatalf("Parse() error = %q, want %q", got, c.Error)
			}
		})
	}
}

func TestCheckMethod(t *testing.T) {
	tests := []struct {
		method string
		ok     bool
	}{
		{"", true}, {"GET", true}, {"get", true}, {"POST", true}, {"Post", true},
		{"PUT", false}, {"PATCH", false}, {"DELETE", false}, {"CONNECT", false}, {"TRACE", false}, {"G ET", false},
	}
	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			if err := CheckMethod(tt.method); (err == nil) != tt.ok {
				t.Fatalf("CheckMethod(%q) = %v, want ok=%v", tt.method, err, tt.ok)
			}
		})
	}
}

func TestCheckHeader(t *testing.T) {
	tests := []struct {
		name string
		ok   bool
	}{
		{"X-Tenant", true}, {"Accept", true}, {"Authorization", true},
		{"", false}, {" ", false}, {"host", false}, {"COOKIE", false}, {"content-length", false},
		{"connection", false}, {"Keep-Alive", false}, {"te", false}, {"Upgrade", false},
		{"Proxy-Authorization", false}, {"x-grafana-org-id", false}, {"X-Grafana-Id", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := CheckHeader(tt.name); (err == nil) != tt.ok {
				t.Fatalf("CheckHeader(%q) = %v, want ok=%v", tt.name, err, tt.ok)
			}
		})
	}
}

func TestMethodOrDefault(t *testing.T) {
	if got := (&Request{}).MethodOrDefault(); got != "GET" {
		t.Errorf("default method = %q, want GET", got)
	}
	if got := (&Request{Method: "post"}).MethodOrDefault(); got != "POST" {
		t.Errorf("method = %q, want POST", got)
	}
}
