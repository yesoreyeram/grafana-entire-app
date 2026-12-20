package registry

import "github.com/yesoreyeram/grafana-entire-app/pkg/manifest"

// Change is what one registry write did, for the audit log (AUD-FR-04).
type Change struct {
	// Created is true when the write added the manifest to the registry.
	Created bool
	// FromRevision is the published revision before the write; 0 when none.
	FromRevision int
	// ToRevision is the published revision after the write; 0 when none
	// (never published, or deleted).
	ToRevision int
	// Summary is what a publish changed (AUD-FR-01); nil for other writes.
	Summary *manifest.ChangeSummary
	// Orphaned lists the connections a forced delete left without a manifest.
	Orphaned []Connection
}

// Result is the registry after a write and what the write changed. It embeds
// the registry, so callers read entries as on a Registry.
type Result struct {
	*Registry
	Change Change
}

// publishedRevision is the entry's current published revision; 0 when the
// entry is absent or has never been published.
func publishedRevision(e *Entry) int {
	if e == nil || e.Current == nil {
		return 0
	}
	return e.Current.Revision
}
