package manifest

import "fmt"

// validateFrames checks every query's frame.rows and frame.fields[].path as
// JSONPath (MAN-FR-21), so a bad path fails when the manifest is published,
// not first when a query runs. validateFrames in src/shared/manifest.ts
// applies the same checks in the same order.
func (m *Manifest) validateFrames() error {
	for _, q := range m.Queries {
		if err := q.Frame.validate(); err != nil {
			return fmt.Errorf("query %s: %w", quote(q.ID), err)
		}
	}
	return nil
}

// validate checks the frame's rows path, then each field's path.
func (f *Frame) validate() error {
	if err := CheckPath(f.Rows); err != nil {
		return fmt.Errorf("frame.rows: %w", err)
	}
	for i, field := range f.Fields {
		if err := CheckPath(field.Path); err != nil {
			return fmt.Errorf("frame.fields[%d].path: %w", i, err)
		}
	}
	return nil
}
