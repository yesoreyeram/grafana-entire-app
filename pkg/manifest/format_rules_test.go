package manifest

import (
	"fmt"
	"strings"
	"testing"
)

func manifestWithQueries(n int, extra string) string {
	queries := make([]string, n)
	for i := range queries {
		queries[i] = fmt.Sprintf(`{"id":"q%d","request":{"path":"/q"}}`, i)
	}
	return `{"name":"m"` + extra + `,"queries":[` + strings.Join(queries, ",") + `]}`
}

func TestParseMigratesUnversionedManifests(t *testing.T) {
	m, err := Parse(`{"name":"m","queries":[{"id":"a","request":{"path":"/a"}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version == nil || *m.Version != SchemaVersion || m.Kind != KindHTTP {
		t.Fatalf("migrated to version %v kind %q, want %d and %q", m.Version, m.Kind, SchemaVersion, KindHTTP)
	}
}

func TestParseKeepsDeclaredKindAndVersion(t *testing.T) {
	m, err := Parse(`{"schemaVersion":1,"kind":"sql","name":"m","queries":[{"id":"a","request":{"path":"/a"}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if *m.Version != 1 || m.Kind != KindSQL {
		t.Fatalf("got version %d kind %q", *m.Version, m.Kind)
	}
}

func TestParseLimits(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{"max queries", manifestWithQueries(MaxQueries, ""), ""},
		{"too many queries", manifestWithQueries(MaxQueries+1, ""), "at most 200 queries"},
		{"at the size limit", `{"name":"m","description":"` + strings.Repeat("x", MaxBytes-200) + `","queries":[{"id":"a","request":{"path":"/a"}}]}`, ""},
		{"over the size limit", `{"name":"m","description":"` + strings.Repeat("x", MaxBytes) + `","queries":[{"id":"a","request":{"path":"/a"}}]}`, "larger than 256 KiB"},
		{"size counts bytes, not characters", `{"name":"m","description":"` + strings.Repeat("é", MaxBytes/2) + `","queries":[{"id":"a","request":{"path":"/a"}}]}`, "larger than 256 KiB"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.raw)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("Parse() unexpected error: %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Fatalf("Parse() error = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestDecodeErrorNamesTheField(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{`{"schemaVersion":"1","queries":[]}`, "schemaVersion must be a whole number, not string"},
		{`{"schemaVersion":1.5,"queries":[]}`, "schemaVersion must be a whole number, not number 1.5"},
		{`{"kind":3,"queries":[]}`, "kind must be a string, not number"},
		{`{"queries":{}}`, "queries must be a list, not object"},
		{`{"queries":[{"id":"a","params":[{"key":"k","required":"yes"}]}]}`, "must be true or false, not string"},
		{`{`, "not valid JSON"},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			if _, err := Parse(tt.raw); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Parse() error = %v, want containing %q", err, tt.want)
			}
		})
	}
}
