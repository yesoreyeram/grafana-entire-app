package manifest

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

type compareFixtures struct {
	Cases []struct {
		Name     string          `json:"name"`
		Prev     json.RawMessage `json:"prev"`
		Next     json.RawMessage `json:"next"`
		Breaking []string        `json:"breaking"`
		Security []string        `json:"security"`
		Changes  []string        `json:"changes"`
	} `json:"cases"`
}

// TestSharedCompareFixtures runs the cases compareManifests in
// src/shared/manifest.test.ts also runs: both give the same summary (AUD-FR-01).
func TestSharedCompareFixtures(t *testing.T) {
	raw, err := os.ReadFile("testdata/compare.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx compareFixtures
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	if len(fx.Cases) == 0 {
		t.Fatal("no fixtures")
	}
	for _, c := range fx.Cases {
		t.Run(c.Name, func(t *testing.T) {
			var prev *Manifest
			if len(c.Prev) > 0 {
				prev = mustParse(t, c.Prev)
			}
			got := Compare(prev, mustParse(t, c.Next))
			want := ChangeSummary{Breaking: c.Breaking, Changes: c.Changes}
			if len(c.Security) > 0 {
				want.Security = c.Security
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("Compare() = %+v, want %+v", got, want)
			}
		})
	}
}

func TestCompareMigratesOlderManifests(t *testing.T) {
	prev, err := Decode([]byte(`{"name":"m","queries":[{"id":"a","request":{"path":"/a"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	next := mustParse(t, json.RawMessage(`{"schemaVersion":1,"kind":"http","name":"m","queries":[{"id":"a","request":{"path":"/a"}}]}`))
	got := Compare(prev, next)
	if len(got.Breaking)+len(got.Security)+len(got.Changes) != 0 {
		t.Fatalf("Compare() = %+v, want no changes after migration", got)
	}
}

func TestDecode(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		// A rule the manifest breaks doesn't stop Decode: it reads stored revisions.
		{name: "rules are not applied", raw: `{"schemaVersion":1,"kind":"http","name":"m","queries":[]}`},
		{name: "not JSON", raw: `{`, wantErr: true},
		{name: "newer schema version", raw: `{"schemaVersion":99,"queries":[]}`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := Decode([]byte(tt.raw))
			if (err != nil) != tt.wantErr {
				t.Fatalf("Decode() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && m.Kind != KindHTTP {
				t.Fatalf("Decode() kind = %q, want %q", m.Kind, KindHTTP)
			}
		})
	}
}

func mustParse(t *testing.T, raw json.RawMessage) *Manifest {
	t.Helper()
	m, err := Parse(string(raw))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	return m
}

// A summary stored before the security list existed reads as having none and
// is written back unchanged (AUTH-UI-02).
func TestChangeSummaryWithoutSecurity(t *testing.T) {
	stored := `{"breaking":[],"changes":["First publish"]}`
	var s ChangeSummary
	if err := json.Unmarshal([]byte(stored), &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Security) != 0 {
		t.Fatalf("Security = %q, want none", s.Security)
	}
	out, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != stored {
		t.Fatalf("written back as %s, want %s", out, stored)
	}
}
