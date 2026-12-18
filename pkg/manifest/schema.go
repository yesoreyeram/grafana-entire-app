package manifest

import (
	"bytes"
	_ "embed" // the manifest JSON Schema is compiled into the binary
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// The JSON Schema of the manifest format (MAN-FR-10). The source of truth is
// src/schemas/manifest.schema.json, which the editor also uses; this copy is
// kept identical by TestSchemaMatchesFrontendCopy.
//
//go:generate cp ../../src/schemas/manifest.schema.json manifest.schema.json
//go:embed manifest.schema.json
var schemaJSON []byte

// SchemaID is the $id of the manifest schema.
const SchemaID = "https://github.com/yesoreyeram/grafana-entire-app/schemas/manifest.schema.json"

var compiledSchema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	return compileSchema(schemaJSON)
})

func compileSchema(raw []byte) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decode manifest schema: %w", err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource(SchemaID, doc); err != nil {
		return nil, fmt.Errorf("add manifest schema: %w", err)
	}
	schema, err := c.Compile(SchemaID)
	if err != nil {
		return nil, fmt.Errorf("compile manifest schema: %w", err)
	}
	return schema, nil
}

// validateSchema checks the raw manifest against the JSON Schema and reports
// every violation, sorted, with its JSON pointer. The messages match
// schemaErrors in src/shared/manifestSchema.ts (MAN-NFR-02).
func validateSchema(raw string) error {
	schema, err := compiledSchema()
	if err != nil {
		return err
	}
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(raw))
	if err != nil {
		return fmt.Errorf("manifest is not valid JSON: %w", err)
	}
	err = schema.Validate(doc)
	if err == nil {
		return nil
	}
	var verr *jsonschema.ValidationError
	if !errors.As(err, &verr) {
		return fmt.Errorf("validate manifest schema: %w", err)
	}
	return fmt.Errorf("manifest does not match the schema: %s", strings.Join(schemaMessages(verr), "; "))
}

// schemaMessages flattens a validation error tree into sorted, unique messages.
func schemaMessages(root *jsonschema.ValidationError) []string {
	var out []string
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			out = append(out, leafMessages(e)...)
			return
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(root)
	sort.Strings(out)
	return slices.Compact(out)
}

func leafMessages(e *jsonschema.ValidationError) []string {
	at := pointer(e.InstanceLocation)
	switch k := e.ErrorKind.(type) {
	case *kind.AdditionalProperties:
		return prefixEach(at, "unknown property %q", k.Properties)
	case *kind.Required:
		return prefixEach(at, "missing property %q", k.Missing)
	case *kind.Type:
		want := slices.Clone(k.Want)
		sort.Strings(want)
		return []string{fmt.Sprintf("%s: must be %s", at, strings.Join(want, " or "))}
	case *kind.Enum:
		return []string{fmt.Sprintf("%s: must be one of %s", at, joinJSON(k.Want))}
	default:
		path := e.ErrorKind.KeywordPath()
		keyword := "schema"
		if len(path) > 0 {
			keyword = path[len(path)-1]
		}
		return []string{fmt.Sprintf("%s: is not valid (%s)", at, keyword)}
	}
}

func prefixEach(at, format string, values []string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		out = append(out, at+": "+fmt.Sprintf(format, v))
	}
	return out
}

// pointer renders an instance location as a JSON pointer; "/" is the manifest itself.
func pointer(tokens []string) string {
	if len(tokens) == 0 {
		return "/"
	}
	escaper := strings.NewReplacer("~", "~0", "/", "~1")
	var b strings.Builder
	for _, t := range tokens {
		b.WriteString("/")
		b.WriteString(escaper.Replace(t))
	}
	return b.String()
}

func joinJSON(values []any) string {
	parts := make([]string, 0, len(values))
	for _, v := range values {
		b, err := json.Marshal(v)
		if err != nil {
			b = []byte(fmt.Sprint(v))
		}
		parts = append(parts, string(b))
	}
	return strings.Join(parts, ", ")
}
