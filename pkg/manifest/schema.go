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

// schemaReport is the schema check of one manifest, split in two so Parse can
// report shape problems (a value of the wrong type, an unknown property) before
// its rules read the manifest, and every other violation after them. The
// TypeScript validator splits checkSchema in src/shared/manifestSchema.ts the
// same way (MAN-NFR-02).
type schemaReport struct {
	shape []string
	other []string
}

// all returns every violation, sorted.
func (r schemaReport) all() []string {
	out := append(slices.Clone(r.shape), r.other...)
	sort.Strings(out)
	return out
}

// checkSchema decodes the raw manifest and checks it against the JSON Schema.
// Every violation is reported with its JSON pointer; the messages match
// schemaMessage in src/shared/manifestSchema.ts.
func checkSchema(raw string) (schemaReport, error) {
	schema, err := compiledSchema()
	if err != nil {
		return schemaReport{}, err
	}
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(raw))
	if err != nil {
		return schemaReport{}, fmt.Errorf("manifest is not valid JSON: %w", err)
	}
	err = schema.Validate(doc)
	if err == nil {
		return schemaReport{}, nil
	}
	var verr *jsonschema.ValidationError
	if !errors.As(err, &verr) {
		return schemaReport{}, fmt.Errorf("validate manifest schema: %w", err)
	}
	return newSchemaReport(verr), nil
}

// schemaError joins violations into one error, or returns nil when there are none.
func schemaError(messages []string) error {
	if len(messages) == 0 {
		return nil
	}
	return fmt.Errorf("manifest does not match the schema: %s", strings.Join(messages, "; "))
}

// schemaIssue is one violation and whether it is about the manifest's shape.
type schemaIssue struct {
	message string
	shape   bool
}

// newSchemaReport flattens a validation error tree into sorted, unique messages.
func newSchemaReport(root *jsonschema.ValidationError) schemaReport {
	var report schemaReport
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			for _, issue := range leafIssues(e) {
				if issue.shape {
					report.shape = append(report.shape, issue.message)
				} else {
					report.other = append(report.other, issue.message)
				}
			}
			return
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(root)
	sort.Strings(report.shape)
	sort.Strings(report.other)
	report.shape = slices.Compact(report.shape)
	report.other = slices.Compact(report.other)
	return report
}

// leafIssues words one leaf violation. Wrong types and unknown properties are
// shape issues: the rules can't read a manifest that has them.
func leafIssues(e *jsonschema.ValidationError) []schemaIssue {
	at := pointer(e.InstanceLocation)
	switch k := e.ErrorKind.(type) {
	case *kind.AdditionalProperties:
		return shapeIssues(prefixEach(at, "unknown property %s", k.Properties))
	case *kind.Type:
		want := slices.Clone(k.Want)
		sort.Strings(want)
		return shapeIssues([]string{fmt.Sprintf("%s: must be %s", at, strings.Join(want, " or "))})
	case *kind.Required:
		return otherIssues(prefixEach(at, "missing property %s", k.Missing))
	case *kind.Enum:
		return otherIssues([]string{fmt.Sprintf("%s: must be one of %s", at, joinJSON(k.Want))})
	default:
		path := e.ErrorKind.KeywordPath()
		keyword := "schema"
		if len(path) > 0 {
			keyword = path[len(path)-1]
		}
		return otherIssues([]string{fmt.Sprintf("%s: is not valid (%s)", at, keyword)})
	}
}

func shapeIssues(messages []string) []schemaIssue { return toIssues(messages, true) }

func otherIssues(messages []string) []schemaIssue { return toIssues(messages, false) }

func toIssues(messages []string, shape bool) []schemaIssue {
	out := make([]schemaIssue, len(messages))
	for i, m := range messages {
		out[i] = schemaIssue{message: m, shape: shape}
	}
	return out
}

func prefixEach(at, format string, values []string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		out = append(out, at+": "+fmt.Sprintf(format, quote(v)))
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
