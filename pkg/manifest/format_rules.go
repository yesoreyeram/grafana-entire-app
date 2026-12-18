package manifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
)

// Connector kinds (MAN-FR-15). The kind selects the runtime that executes the
// manifest's queries.
const (
	KindHTTP = "http"
	KindSQL  = "sql"
)

// SchemaVersion is the newest manifest format this build understands (MAN-FR-16).
const SchemaVersion = 1

// Size limits (MAN-NFR-01). They keep the registry inside the app settings budget
// and bound the work of parsing and validating a manifest.
const (
	MaxBytes   = 256 << 10
	MaxQueries = 200
)

var kinds = []string{KindHTTP, KindSQL}

// upgrades[v] migrates a manifest from schema version v to v+1. Version 0 is the
// unversioned format of earlier builds: version 1 without kind and schemaVersion,
// where every manifest was an HTTP manifest.
var upgrades = []func(*Manifest){
	func(m *Manifest) {
		if m.Kind == "" {
			m.Kind = KindHTTP
		}
	},
}

// checkSize rejects manifests over MaxBytes before they are decoded.
func checkSize(raw string) error {
	if len(raw) > MaxBytes {
		return fmt.Errorf("manifest is larger than %d KiB (%d bytes)", MaxBytes>>10, len(raw))
	}
	return nil
}

// migrate brings a decoded manifest up to SchemaVersion. A manifest without a
// schemaVersion is version 0; one newer than this build is refused rather than
// half-understood.
func (m *Manifest) migrate() error {
	version := 0
	if m.Version != nil {
		version = *m.Version
		if version < 1 {
			return fmt.Errorf("schemaVersion must be a whole number of at least 1, not %d", version)
		}
	}
	if version > SchemaVersion {
		return fmt.Errorf("schemaVersion %d is newer than this plugin supports (%d): upgrade the Entire plugin", version, SchemaVersion)
	}
	for v := version; v < SchemaVersion; v++ {
		upgrades[v](m)
	}
	current := SchemaVersion
	m.Version = &current
	return nil
}

// validateFormat checks the kind and the query count of a migrated manifest.
func (m *Manifest) validateFormat() error {
	if m.Kind == "" {
		return fmt.Errorf("kind must be http or sql: every manifest with a schemaVersion declares its kind")
	}
	if !slices.Contains(kinds, m.Kind) {
		return fmt.Errorf("kind must be http or sql, not %q", m.Kind)
	}
	if len(m.Queries) > MaxQueries {
		return fmt.Errorf("a manifest can have at most %d queries, not %d", MaxQueries, len(m.Queries))
	}
	return nil
}

// decodeError explains a JSON decoding error in manifest terms: a value of the
// wrong type names the field and the expected type instead of a Go type.
func decodeError(err error) error {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) && typeErr.Field != "" {
		return fmt.Errorf("manifest is not valid: %s must be %s, not %s", typeErr.Field, describeType(typeErr.Type), typeErr.Value)
	}
	return fmt.Errorf("manifest is not valid JSON: %w", err)
}

func describeType(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return "a whole number"
	case reflect.Float32, reflect.Float64:
		return "a number"
	case reflect.String:
		return "a string"
	case reflect.Bool:
		return "true or false"
	case reflect.Slice, reflect.Array:
		return "a list"
	default:
		return "an object"
	}
}
