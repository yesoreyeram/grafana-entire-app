package manifest

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSchemaMatchesFrontendCopy(t *testing.T) {
	frontend, err := os.ReadFile("../../src/schemas/manifest.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(frontend, schemaJSON) {
		t.Fatal("pkg/manifest/manifest.schema.json differs from src/schemas/manifest.schema.json: run go generate ./pkg/manifest")
	}
}

func TestSchemaCompiles(t *testing.T) {
	if _, err := compiledSchema(); err != nil {
		t.Fatal(err)
	}
	if _, err := compileSchema([]byte("{")); err == nil {
		t.Fatal("compileSchema accepted invalid JSON")
	}
	if _, err := compileSchema([]byte(`{"type": 5}`)); err == nil {
		t.Fatal("compileSchema accepted an invalid schema")
	}
}

func TestSamplesMatchSchema(t *testing.T) {
	files, err := filepath.Glob("../../src/samples/*.manifest.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no samples found: %v", err)
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			raw, err := os.ReadFile(f) // #nosec G304 -- test fixture path from a fixed glob
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Parse(string(raw)); err != nil {
				t.Fatalf("sample does not validate: %v", err)
			}
		})
	}
}

func TestValidateSchema(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{name: "valid", raw: `{"$schema":"x","queries":[{"id":"a","request":{"path":"/a"}}]}`},
		{
			name: "every unknown property, sorted",
			raw:  `{"queriess":[],"queries":[{"id":"a","reqest":{}}]}`,
			want: []string{`/: unknown property "queriess"`, `/queries/0: unknown property "reqest"`},
		},
		{name: "missing required", raw: `{"queries":[{"label":"x"}]}`, want: []string{`/queries/0: missing property "id"`}},
		{name: "wrong type", raw: `{"queries":[],"description":5}`, want: []string{"/description: must be string"}},
		{name: "union type", raw: `{"queries":[],"connection":{"fields":[{"key":"k","default":{}}]}}`, want: []string{"/connection/fields/0/default: must be array or boolean or number or string"}},
		{name: "enum", raw: `{"queries":[{"id":"a","frame":{"fields":[{"name":"n","path":"$","type":"date"}]}}]}`, want: []string{`/queries/0/frame/fields/0/type: must be one of "string", "number", "boolean", "time"`}},
		{name: "other keyword", raw: `{"queries":[],"schemaVersion":0}`, want: []string{"/schemaVersion: is not valid (minimum)"}},
		{name: "pointer escaping", raw: `{"queries":[{"id":"a","request":{"headers":{"a/b~c":1}}}]}`, want: []string{"/queries/0/request/headers/a~1b~0c: must be string"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateSchema(tt.raw)
			if len(tt.want) == 0 {
				if err != nil {
					t.Fatalf("validateSchema() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("validateSchema() = nil, want %v", tt.want)
			}
			want := "manifest does not match the schema: " + strings.Join(tt.want, "; ")
			if err.Error() != want {
				t.Fatalf("validateSchema() =\n  %v\nwant\n  %v", err, want)
			}
		})
	}
}

func TestParseRunsSchemaLast(t *testing.T) {
	// The rule error wins over the schema error for the same manifest.
	_, err := Parse(`{"url":{"type":"ftp"},"extra":1,"queries":[{"id":"a"}]}`)
	if err == nil || !strings.Contains(err.Error(), "url.type must be") {
		t.Fatalf("Parse() = %v, want the url.type rule error", err)
	}
	_, err = Parse(`{"extra":1,"queries":[{"id":"a"}]}`)
	if err == nil || !strings.Contains(err.Error(), `/: unknown property "extra"`) {
		t.Fatalf("Parse() = %v, want the schema error", err)
	}
}

func FuzzValidateSchema(f *testing.F) {
	f.Add(`{"queries":[{"id":"a"}]}`)
	f.Add(`{"queries":[{"id":"a","x":{"y":[1,2]}}]}`)
	f.Add(`[]`)
	f.Fuzz(func(t *testing.T, raw string) {
		_ = validateSchema(raw) // must not panic
	})
}
