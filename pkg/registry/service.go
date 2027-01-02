package registry

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// SettingsStore reads and writes the app's settings.
type SettingsStore interface {
	LoadSettings(ctx context.Context) (*Settings, error)
	SaveSettings(ctx context.Context, s *Settings) error
}

// ConnectionLister finds the connections that use a manifest.
type ConnectionLister interface {
	ConnectionsUsing(ctx context.Context, name string) ([]Connection, error)
}

// Service applies registry writes. Writes in one process are serialized, so
// the entry-tag check and the save happen without another write in between.
type Service struct {
	store       SettingsStore
	connections ConnectionLister
	now         func() time.Time
	newEtag     func() string
	mu          sync.Mutex
}

// NewService returns a Service over the given store and connection lister.
func NewService(store SettingsStore, connections ConnectionLister) *Service {
	return &Service{store: store, connections: connections, now: time.Now, newEtag: randomEtag}
}

// Expected is the entry tag a writer read before changing a manifest. Nil
// means the writer expects to create the manifest: it must not exist yet.
type Expected *string

// Load returns the registry.
func (s *Service) Load(ctx context.Context) (*Registry, error) {
	settings, err := s.store.LoadSettings(ctx)
	if err != nil {
		return nil, err
	}
	return decode(settings.JSONData["registry"])
}

// SaveDraft stores an unpublished edit (REG-FR-02).
func (s *Service) SaveDraft(ctx context.Context, name string, raw json.RawMessage, expected Expected, user string) (*Result, error) {
	m, err := validManifest(name, raw)
	if err != nil {
		return nil, err
	}
	return s.update(ctx, name, expected, func(r *Registry) error {
		e, err := entryFor(r, name)
		if err != nil {
			return err
		}
		e.Draft = &Draft{Manifest: m.raw, UpdatedAt: s.timestamp(), UpdatedBy: user}
		return nil
	})
}

// DiscardDraft drops the unpublished edit.
func (s *Service) DiscardDraft(ctx context.Context, name string, expected Expected) (*Result, error) {
	return s.update(ctx, name, expected, func(r *Registry) error {
		if e := r.Manifests[name]; e != nil {
			e.Draft = nil
		}
		return nil
	})
}

// Publish makes the manifest the live definition for every connection; the
// previous one moves to history (REG-FR-02, REG-FR-05). The new revision
// records what changed from the previous one (AUD-FR-01).
func (s *Service) Publish(ctx context.Context, name string, raw json.RawMessage, expected Expected, user string) (*Result, error) {
	m, err := validManifest(name, raw)
	if err != nil {
		return nil, err
	}
	var summary manifest.ChangeSummary
	result, err := s.update(ctx, name, expected, func(r *Registry) error {
		e, err := entryFor(r, name)
		if err != nil {
			return err
		}
		summary = summarize(e.Current, m.parsed)
		next := 1
		if e.Current != nil {
			next = e.Current.Revision + 1
			e.History = append([]Revision{*e.Current}, e.History...)
			if len(e.History) > HistoryLimit {
				e.History = e.History[:HistoryLimit]
			}
		}
		e.Current = &Revision{Revision: next, Manifest: m.raw, PublishedAt: s.timestamp(), PublishedBy: user, Summary: &summary}
		e.Draft = nil
		return nil
	})
	if err != nil {
		return nil, err
	}
	result.Change.Summary = &summary
	return result, nil
}

// summarize compares the published revision with the manifest replacing it.
// A revision stored by an earlier build that no longer decodes is reported
// as such, rather than as a first publish.
func summarize(current *Revision, next *manifest.Manifest) manifest.ChangeSummary {
	if current == nil {
		return manifest.Compare(nil, next)
	}
	prev, err := manifest.Decode(current.Manifest)
	if err != nil {
		return manifest.ChangeSummary{Breaking: []string{}, Changes: []string{unreadablePrevious}}
	}
	return manifest.Compare(prev, next)
}

// unreadablePrevious summarizes a publish over a revision that can't be read.
const unreadablePrevious = "Replaces a revision that could not be read"

// Delete removes a manifest. Unless forced, it is refused while connections
// use it; they are looked up now, not taken from the caller (REG-FR-06). A
// forced delete also looks them up, so the audit log can name the
// connections it leaves without a manifest (AUD-FR-04).
func (s *Service) Delete(ctx context.Context, name string, expected Expected, force bool) (*Result, error) {
	used, err := s.connections.ConnectionsUsing(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("listing the connections that use manifest %q: %w", name, err)
	}
	if len(used) > 0 && !force {
		return nil, &InUseError{Manifest: name, Connections: used}
	}
	result, err := s.update(ctx, name, expected, func(r *Registry) error {
		delete(r.Manifests, name)
		return nil
	})
	if err != nil {
		return nil, err
	}
	result.Change.Orphaned = used
	return result, nil
}

// update is the read-check-modify-write of one entry.
func (s *Service) update(ctx context.Context, name string, expected Expected, change func(*Registry) error) (*Result, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	settings, err := s.store.LoadSettings(ctx)
	if err != nil {
		return nil, err
	}
	r, err := decode(settings.JSONData["registry"])
	if err != nil {
		return nil, err
	}
	if err := checkEtag(name, r.Manifests[name], expected); err != nil {
		return nil, err
	}
	before := r.Manifests[name]
	fromRevision := publishedRevision(before)
	if err := change(r); err != nil {
		return nil, err
	}
	after := r.Manifests[name]
	if after != nil {
		after.Etag = s.newEtag()
	}
	encoded, err := json.Marshal(r)
	if err != nil {
		return nil, fmt.Errorf("encoding the registry: %w", err)
	}
	settings.JSONData["registry"] = encoded
	if err := s.store.SaveSettings(ctx, settings); err != nil {
		return nil, err
	}
	return &Result{Registry: r, Change: Change{
		Created:      before == nil && after != nil,
		FromRevision: fromRevision,
		ToRevision:   publishedRevision(after),
	}}, nil
}

func checkEtag(name string, stored *Entry, expected Expected) error {
	matches := stored == nil
	if expected != nil {
		matches = stored != nil && stored.Etag == *expected
	}
	if !matches {
		return &ConflictError{Manifest: name, Exists: stored != nil}
	}
	return nil
}

// entryFor returns the named entry, creating it when the name is valid for a
// new manifest.
func entryFor(r *Registry, name string) (*Entry, error) {
	if e := r.Manifests[name]; e != nil {
		return e, nil
	}
	if !newNamePattern.MatchString(name) {
		return nil, &InvalidError{Reason: "a new manifest name must use lowercase letters, digits and dashes, start with a letter or digit, and have at most 63 characters"}
	}
	if name == reservedName {
		return nil, &InvalidError{Reason: fmt.Sprintf("the manifest name %q is reserved: choose another name", name)}
	}
	e := &Entry{Name: name, History: []Revision{}}
	r.Manifests[name] = e
	return e, nil
}

// checkedManifest is a manifest that passed manifest.Parse: the JSON stored
// in the registry and its parsed form.
type checkedManifest struct {
	raw    json.RawMessage
	parsed *manifest.Manifest
}

// validManifest checks the manifest with the same rules connections run it
// under (manifest.Parse) and stores it under the registry name.
func validManifest(name string, raw json.RawMessage) (checkedManifest, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return checkedManifest{}, &InvalidError{Reason: "the manifest must be a JSON object"}
	}
	nameJSON, err := json.Marshal(name)
	if err != nil {
		return checkedManifest{}, err
	}
	fields["name"] = nameJSON
	named, err := json.Marshal(fields)
	if err != nil {
		return checkedManifest{}, err
	}
	parsed, err := manifest.Parse(string(named))
	if err != nil {
		return checkedManifest{}, &InvalidError{Reason: err.Error()}
	}
	return checkedManifest{raw: named, parsed: parsed}, nil
}

// maxNameLength bounds manifest names; they are map keys and URL segments.
const maxNameLength = 100

// newNamePattern is the name rule for new manifests, as in the editor (MAN-FR-01).
// Existing entries keep whatever name they were stored under.
var newNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// reservedName is the address of the editor's create form (/manifests/new), so
// a manifest with this name could never be opened (REG-FR-17).
const reservedName = "new"

func checkName(name string) error {
	if name == "" || len(name) > maxNameLength {
		return &InvalidError{Reason: fmt.Sprintf("a manifest name must be 1 to %d characters", maxNameLength)}
	}
	return nil
}

func (s *Service) timestamp() string { return s.now().UTC().Format(time.RFC3339Nano) }

func randomEtag() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand never fails on supported platforms; fall back to the clock.
		return fmt.Sprintf("%016x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}
