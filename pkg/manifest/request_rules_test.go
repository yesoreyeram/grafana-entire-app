package manifest

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// validationFixtures are shared with src/shared/manifest.test.ts so the Go and
// TypeScript validators accept and reject the same manifests (MAN-NFR-02).
type validationFixtures struct {
	Cases []struct {
		Name     string          `json:"name"`
		Manifest json.RawMessage `json:"manifest"`
		Error    string          `json:"error"`
	} `json:"cases"`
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
			_, err := Parse(string(c.Manifest))
			switch {
			case c.Error == "" && err != nil:
				t.Fatalf("Parse() unexpected error: %v", err)
			case c.Error != "" && (err == nil || !strings.Contains(err.Error(), c.Error)):
				t.Fatalf("Parse() error = %v, want containing %q", err, c.Error)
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
