package registry

import (
	"fmt"
	"strings"
)

// ConflictError reports that the entry changed after the writer read it;
// nothing was written (REG-FR-07).
type ConflictError struct {
	Manifest string
	Exists   bool
}

func (e *ConflictError) Error() string {
	if e.Exists {
		return fmt.Sprintf("manifest %q was changed by someone else after you opened it; nothing was saved", e.Manifest)
	}
	return fmt.Sprintf("manifest %q was deleted by someone else after you opened it; nothing was saved", e.Manifest)
}

// InUseError reports that connections still use a manifest being deleted (REG-FR-06).
type InUseError struct {
	Manifest    string
	Connections []Connection
}

func (e *InUseError) Error() string {
	names := make([]string, len(e.Connections))
	for i, c := range e.Connections {
		names[i] = c.Name
	}
	return fmt.Sprintf("manifest %q is used by %d connection(s): %s; nothing was deleted",
		e.Manifest, len(e.Connections), strings.Join(names, ", "))
}

// InvalidError reports a request the registry refuses to store.
type InvalidError struct {
	Reason string
}

func (e *InvalidError) Error() string { return e.Reason }
