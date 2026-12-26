// Package registry changes the manifest registry on the server (REG-FR-08).
//
// The registry lives in the app's plugin settings (jsonData.registry). Every
// write is validated here, checked against the entry tag the writer read
// (REG-FR-07) and attributed to the signed-in user, so the browser never
// writes the settings directly.
package registry

import (
	"encoding/json"
	"fmt"

	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// HistoryLimit is how many earlier published revisions an entry keeps (REG-FR-05).
const HistoryLimit = 10

// Revision is one published definition of a manifest.
type Revision struct {
	Revision    int             `json:"revision"`
	Manifest    json.RawMessage `json:"manifest"`
	PublishedAt string          `json:"publishedAt"`
	PublishedBy string          `json:"publishedBy,omitempty"`
	// Summary is what this revision changed from the one before it
	// (AUD-FR-01), computed on the server when it was published. Revisions
	// published by earlier builds have none.
	Summary *manifest.ChangeSummary `json:"summary,omitempty"`
}

// Draft is an unpublished edit; connections never run it.
type Draft struct {
	Manifest  json.RawMessage `json:"manifest"`
	UpdatedAt string          `json:"updatedAt"`
	UpdatedBy string          `json:"updatedBy,omitempty"`
}

// Entry is one manifest in the registry.
type Entry struct {
	Name    string     `json:"name"`
	Etag    string     `json:"etag"`
	Current *Revision  `json:"current,omitempty"`
	Draft   *Draft     `json:"draft,omitempty"`
	History []Revision `json:"history"`
}

// Registry holds every manifest of an org, by name.
type Registry struct {
	Manifests map[string]*Entry `json:"manifests"`
}

// storedEntry also reads the versioned format of earlier builds, where the
// last version was the published one.
type storedEntry struct {
	Entry
	Versions []struct {
		Version     int             `json:"version"`
		Manifest    json.RawMessage `json:"manifest"`
		PublishedAt string          `json:"publishedAt"`
		PublishedBy string          `json:"publishedBy,omitempty"`
	} `json:"versions"`
}

// decode reads a stored registry, upgrading entries saved in the earlier
// versioned format. An absent registry is empty.
func decode(raw json.RawMessage) (*Registry, error) {
	r := &Registry{Manifests: map[string]*Entry{}}
	if len(raw) == 0 || string(raw) == "null" {
		return r, nil
	}
	var stored struct {
		Manifests map[string]storedEntry `json:"manifests"`
	}
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, fmt.Errorf("the stored registry is not valid: %w", err)
	}
	for name, s := range stored.Manifests {
		e := s.Entry
		e.Name = name
		if len(s.Versions) > 0 {
			e = upgradeVersions(name, s)
		}
		if e.History == nil {
			e.History = []Revision{}
		}
		r.Manifests[name] = &e
	}
	return r, nil
}

func upgradeVersions(name string, s storedEntry) Entry {
	revs := make([]Revision, len(s.Versions))
	for i, v := range s.Versions {
		revs[i] = Revision{Revision: v.Version, Manifest: v.Manifest, PublishedAt: v.PublishedAt, PublishedBy: v.PublishedBy}
	}
	last := revs[len(revs)-1]
	history := make([]Revision, 0, len(revs)-1)
	for i := len(revs) - 2; i >= 0 && len(history) < HistoryLimit; i-- {
		history = append(history, revs[i])
	}
	return Entry{Name: name, Current: &last, History: history}
}
