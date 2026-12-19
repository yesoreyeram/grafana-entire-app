package manifest

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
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
		name  string
		raw   string
		want  []string
		shape []string // the subset Parse reports before its rules
	}{
		{name: "valid", raw: `{"$schema":"x","queries":[{"id":"a","request":{"path":"/a"}}]}`},
		{
			name:  "every unknown property, sorted",
			raw:   `{"queriess":[],"queries":[{"id":"a","reqest":{}}]}`,
			want:  []string{`/: unknown property "queriess"`, `/queries/0: unknown property "reqest"`},
			shape: []string{`/: unknown property "queriess"`, `/queries/0: unknown property "reqest"`},
		},
		{name: "missing required", raw: `{"queries":[{"label":"x"}]}`, want: []string{`/queries/0: missing property "id"`}},
		{name: "wrong type", raw: `{"queries":[],"description":5}`, want: []string{"/description: must be string"}, shape: []string{"/description: must be string"}},
		{name: "union type", raw: `{"queries":[],"connection":{"fields":[{"key":"k","default":{}}]}}`, want: []string{"/connection/fields/0/default: must be array or boolean or number or string"}, shape: []string{"/connection/fields/0/default: must be array or boolean or number or string"}},
		{name: "enum", raw: `{"queries":[{"id":"a","frame":{"fields":[{"name":"n","path":"$","type":"date"}]}}]}`, want: []string{`/queries/0/frame/fields/0/type: must be one of "string", "number", "boolean", "time"`}},
		{name: "other keyword", raw: `{"queries":[],"schemaVersion":0}`, want: []string{"/schemaVersion: is not valid (minimum)"}},
		{name: "pointer escaping", raw: `{"queries":[{"id":"a","request":{"headers":{"a/b~c":1}}}]}`, want: []string{"/queries/0/request/headers/a~1b~0c: must be string"}, shape: []string{"/queries/0/request/headers/a~1b~0c: must be string"}},
		{
			name:  "shape and other together",
			raw:   `{"queries":[{"label":"x","params":"p"}]}`,
			want:  []string{`/queries/0/params: must be array`, `/queries/0: missing property "id"`},
			shape: []string{`/queries/0/params: must be array`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report, err := checkSchema(tt.raw)
			if err != nil {
				t.Fatalf("checkSchema() error = %v", err)
			}
			if !slices.Equal(report.all(), tt.want) {
				t.Fatalf("checkSchema() all =\n  %q\nwant\n  %q", report.all(), tt.want)
			}
			if !slices.Equal(report.shape, tt.shape) {
				t.Fatalf("checkSchema() shape =\n  %q\nwant\n  %q", report.shape, tt.shape)
			}
		})
	}
}

func TestCheckSchemaRejectsInvalidJSON(t *testing.T) {
	if _, err := checkSchema("{"); err == nil || !strings.Contains(err.Error(), "manifest is not valid JSON") {
		t.Fatalf("checkSchema() error = %v, want a JSON error", err)
	}
}

func TestSchemaError(t *testing.T) {
	if err := schemaError(nil); err != nil {
		t.Fatalf("schemaError(nil) = %v, want nil", err)
	}
	if err := schemaError([]string{"/a: x", "/b: y"}); err == nil || err.Error() != "manifest does not match the schema: /a: x; /b: y" {
		t.Fatalf("schemaError() = %v", err)
	}
}

func TestParseSchemaOrder(t *testing.T) {
	// Shape problems are reported first: the rules can't read the manifest.
	_, err := Parse(`{"url":{"type":"ftp"},"extra":1,"queries":[{"id":"a"}]}`)
	if err == nil || !strings.Contains(err.Error(), `/: unknown property "extra"`) {
		t.Fatalf("Parse() = %v, want the shape error", err)
	}
	// Every other schema violation is reported after the rules.
	_, err = Parse(`{"url":{"type":"ftp"},"queries":[{"id":"a","frame":{"fields":[{"name":"n"}]}}]}`)
	if err == nil || !strings.Contains(err.Error(), "url.type must be") {
		t.Fatalf("Parse() = %v, want the url.type rule error", err)
	}
	_, err = Parse(`{"queries":[{"id":"a","frame":{"fields":[{"name":"n"}]}}]}`)
	if err == nil || !strings.Contains(err.Error(), `missing property "path"`) {
		t.Fatalf("Parse() = %v, want the schema error", err)
	}
}

func FuzzCheckSchema(f *testing.F) {
	f.Add(`{"queries":[{"id":"a"}]}`)
	f.Add(`{"queries":[{"id":"a","x":{"y":[1,2]}}]}`)
	f.Add(`[]`)
	f.Fuzz(func(t *testing.T, raw string) {
		_, _ = checkSchema(raw) // must not panic
	})
}
