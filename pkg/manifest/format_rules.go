package manifest

import (
	"fmt"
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
// half-understood. The schema check has already made sure the version is a
// whole number; the messages print it as src/shared/manifest.ts does.
func (m *Manifest) migrate() error {
	version := 0.0
	if m.Version != nil {
		version = *m.Version
		if version < 1 {
			return fmt.Errorf("schemaVersion must be a whole number of at least 1, not %s", formatNumber(version))
		}
	}
	if version > SchemaVersion {
		return fmt.Errorf("schemaVersion %s is newer than this plugin supports (%d): upgrade the Entire plugin", formatNumber(version), SchemaVersion)
	}
	for v := int(version); v < SchemaVersion; v++ {
		upgrades[v](m)
	}
	current := float64(SchemaVersion)
	m.Version = &current
	return nil
}

// validateFormat checks the kind and the query count of a migrated manifest.
func (m *Manifest) validateFormat() error {
	if m.Kind == "" {
		return fmt.Errorf("kind must be http or sql: every manifest with a schemaVersion declares its kind")
	}
	if !slices.Contains(kinds, m.Kind) {
		return fmt.Errorf("kind must be http or sql, not %s", quote(m.Kind))
	}
	if len(m.Queries) > MaxQueries {
		return fmt.Errorf("a manifest can have at most %d queries, not %d", MaxQueries, len(m.Queries))
	}
	return nil
}

// decodeError wraps a decoding error the schema check didn't catch, such as a
// number too large for Go.
func decodeError(err error) error {
	return fmt.Errorf("manifest is not valid: %w", err)
}
