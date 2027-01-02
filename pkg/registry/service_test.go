package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

const validManifestJSON = `{"name":"ignored","url":{"type":"input"},"queries":[{"id":"items","request":{"path":"/items"}}]}`

// memStore is an in-memory SettingsStore that counts saves.
type memStore struct {
	mu       sync.Mutex
	settings Settings
	saves    int
	loadErr  error
	saveErr  error
}

func newMemStore(t *testing.T, registry string) *memStore {
	t.Helper()
	return &memStore{settings: Settings{Enabled: true, JSONData: map[string]json.RawMessage{
		"other":    json.RawMessage(`"kept"`),
		"registry": json.RawMessage(registry),
	}}}
}

func (m *memStore) LoadSettings(context.Context) (*Settings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loadErr != nil {
		return nil, m.loadErr
	}
	copied := Settings{Enabled: m.settings.Enabled, JSONData: map[string]json.RawMessage{}}
	for k, v := range m.settings.JSONData {
		copied.JSONData[k] = v
	}
	return &copied, nil
}

func (m *memStore) SaveSettings(_ context.Context, s *Settings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saveErr != nil {
		return m.saveErr
	}
	m.saves++
	m.settings = *s
	return nil
}

func (m *memStore) registry(t *testing.T) *Registry {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := decode(m.settings.JSONData["registry"])
	if err != nil {
		t.Fatal(err)
	}
	return r
}

type fakeConnections struct {
	used []Connection
	err  error
}

func (f fakeConnections) ConnectionsUsing(context.Context, string) ([]Connection, error) {
	return f.used, f.err
}

func newTestService(store *memStore, conns ConnectionLister) *Service {
	s := NewService(store, conns)
	s.now = func() time.Time { return time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC) }
	n := 0
	s.newEtag = func() string { n++; return fmt.Sprintf("tag%d", n) }
	return s
}

func ptr(s string) *string { return &s }

const publishedDemo = `{"manifests":{"demo":{"name":"demo","etag":"t1","current":{"revision":1,"manifest":` + validManifestJSON + `,"publishedAt":"2026-01-01T00:00:00Z"},"history":[]}}}`

func TestServiceWrites(t *testing.T) {
	ctx := context.Background()
	raw := json.RawMessage(validManifestJSON)

	t.Run("save draft keeps the published manifest, names it and attributes it", func(t *testing.T) {
		store := newMemStore(t, publishedDemo)
		r, err := newTestService(store, fakeConnections{}).SaveDraft(ctx, "demo", raw, ptr("t1"), "alice")
		if err != nil {
			t.Fatal(err)
		}
		e := r.Manifests["demo"]
		if e.Draft == nil || e.Draft.UpdatedBy != "alice" || e.Current.Revision != 1 || e.Etag != "tag1" {
			t.Fatalf("unexpected entry: %+v", e)
		}
		var named struct{ Name string }
		_ = json.Unmarshal(e.Draft.Manifest, &named)
		if named.Name != "demo" {
			t.Fatalf("draft is stored as %q, want the registry name", named.Name)
		}
		if string(store.settings.JSONData["other"]) != `"kept"` || !store.settings.Enabled {
			t.Fatal("other settings were not kept")
		}
	})

	t.Run("publish moves the current revision to history and clears the draft", func(t *testing.T) {
		store := newMemStore(t, publishedDemo)
		svc := newTestService(store, fakeConnections{})
		if _, err := svc.SaveDraft(ctx, "demo", raw, ptr("t1"), "alice"); err != nil {
			t.Fatal(err)
		}
		r, err := svc.Publish(ctx, "demo", raw, ptr("tag1"), "bob")
		if err != nil {
			t.Fatal(err)
		}
		e := r.Manifests["demo"]
		if e.Current.Revision != 2 || e.Current.PublishedBy != "bob" || e.Draft != nil || len(e.History) != 1 {
			t.Fatalf("unexpected entry: %+v", e)
		}
		if e.Current.PublishedAt != "2026-12-18T10:00:00Z" {
			t.Fatalf("publishedAt = %q", e.Current.PublishedAt)
		}
	})

	t.Run("history keeps the last ten revisions", func(t *testing.T) {
		store := newMemStore(t, `{}`)
		svc := newTestService(store, fakeConnections{})
		var etag *string
		for range HistoryLimit + 3 {
			r, err := svc.Publish(ctx, "demo", raw, etag, "")
			if err != nil {
				t.Fatal(err)
			}
			etag = ptr(r.Manifests["demo"].Etag)
		}
		e := store.registry(t).Manifests["demo"]
		if e.Current.Revision != HistoryLimit+3 || len(e.History) != HistoryLimit || e.History[0].Revision != HistoryLimit+2 {
			t.Fatalf("revision %d, history %d (first %d)", e.Current.Revision, len(e.History), e.History[0].Revision)
		}
	})

	t.Run("discard draft", func(t *testing.T) {
		store := newMemStore(t, publishedDemo)
		svc := newTestService(store, fakeConnections{})
		if _, err := svc.SaveDraft(ctx, "demo", raw, ptr("t1"), ""); err != nil {
			t.Fatal(err)
		}
		r, err := svc.DiscardDraft(ctx, "demo", ptr("tag1"))
		if err != nil || r.Manifests["demo"].Draft != nil {
			t.Fatalf("draft not discarded: %v", err)
		}
	})
}

// Every write reports what it changed, for the audit log (AUD-FR-04).
func TestServiceWritesReportTheChange(t *testing.T) {
	ctx := context.Background()
	raw := json.RawMessage(validManifestJSON)
	tests := []struct {
		name     string
		registry string
		write    func(*Service) (*Result, error)
		want     Change
	}{
		{"draft creating a manifest", `{}`, func(s *Service) (*Result, error) {
			return s.SaveDraft(ctx, "demo", raw, nil, "alice")
		}, Change{Created: true}},
		{"publish creating a manifest", `{}`, func(s *Service) (*Result, error) {
			return s.Publish(ctx, "demo", raw, nil, "alice")
		}, Change{Created: true, ToRevision: 1}},
		{"draft of a published manifest", publishedDemo, func(s *Service) (*Result, error) {
			return s.SaveDraft(ctx, "demo", raw, ptr("t1"), "alice")
		}, Change{FromRevision: 1, ToRevision: 1}},
		{"publish of the next revision", publishedDemo, func(s *Service) (*Result, error) {
			return s.Publish(ctx, "demo", raw, ptr("t1"), "alice")
		}, Change{FromRevision: 1, ToRevision: 2}},
		{"discard draft", publishedDemo, func(s *Service) (*Result, error) {
			return s.DiscardDraft(ctx, "demo", ptr("t1"))
		}, Change{FromRevision: 1, ToRevision: 1}},
		{"delete of an unused manifest", publishedDemo, func(s *Service) (*Result, error) {
			return s.Delete(ctx, "demo", ptr("t1"), false)
		}, Change{FromRevision: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := tt.write(newTestService(newMemStore(t, tt.registry), fakeConnections{}))
			if err != nil {
				t.Fatal(err)
			}
			got := r.Change
			if got.Created != tt.want.Created || got.FromRevision != tt.want.FromRevision ||
				got.ToRevision != tt.want.ToRevision || len(got.Orphaned) != 0 {
				t.Fatalf("change = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestServiceRefusesInvalidManifests(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name, manifest, entry, want string
	}{
		{"not an object", `[]`, "demo", "must be a JSON object"},
		{"null", `null`, "demo", "must be a JSON object"},
		{"no queries", `{"url":{"type":"input"}}`, "demo", "no queries"},
		{"bad new name", validManifestJSON, "Bad_Name", "lowercase letters"},
		{"64 characters", validManifestJSON, strings.Repeat("a", 64), "at most 63 characters"},
		{"reserved name", validManifestJSON, "new", "reserved"},
		{"empty name", validManifestJSON, "", "1 to 100 characters"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newMemStore(t, publishedDemo)
			svc := newTestService(store, fakeConnections{})
			for _, write := range []func() (*Result, error){
				func() (*Result, error) { return svc.SaveDraft(ctx, tt.entry, json.RawMessage(tt.manifest), nil, "") },
				func() (*Result, error) { return svc.Publish(ctx, tt.entry, json.RawMessage(tt.manifest), nil, "") },
			} {
				_, err := write()
				var invalid *InvalidError
				if !errors.As(err, &invalid) || !strings.Contains(err.Error(), tt.want) {
					t.Fatalf("err = %v, want InvalidError containing %q", err, tt.want)
				}
			}
			if store.saves != 0 {
				t.Fatal("an invalid manifest was saved")
			}
		})
	}
}

func TestServiceEtagConflicts(t *testing.T) {
	ctx := context.Background()
	raw := json.RawMessage(validManifestJSON)
	tests := []struct {
		name       string
		registry   string
		entry      string
		expected   *string
		wantExists bool
		wantOK     bool
	}{
		{"matching tag", publishedDemo, "demo", ptr("t1"), false, true},
		{"create when absent", `{}`, "new-one", nil, false, true},
		{"create with 63 characters", `{}`, strings.Repeat("a", 63), nil, false, true},
		{"edit an entry stored under a reserved name", strings.Replace(publishedDemo, `"demo":`, `"new":`, 1), "new", ptr("t1"), false, true},
		{"stale tag", publishedDemo, "demo", ptr("old"), true, false},
		{"create when someone else created it", publishedDemo, "demo", nil, true, false},
		{"edit after someone else deleted it", `{}`, "demo", ptr("t1"), false, false},
		{"legacy entry without a tag", `{"manifests":{"demo":{"current":{"revision":1,"manifest":{}}}}}`, "demo", ptr(""), false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newMemStore(t, tt.registry)
			_, err := newTestService(store, fakeConnections{}).SaveDraft(ctx, tt.entry, raw, tt.expected, "")
			if tt.wantOK {
				if err != nil || store.saves != 1 {
					t.Fatalf("err = %v, saves = %d", err, store.saves)
				}
				return
			}
			var conflict *ConflictError
			if !errors.As(err, &conflict) || conflict.Exists != tt.wantExists {
				t.Fatalf("err = %v, want ConflictError{Exists: %v}", err, tt.wantExists)
			}
			if store.saves != 0 {
				t.Fatal("a conflicting write was saved")
			}
		})
	}
}

func TestServiceDelete(t *testing.T) {
	ctx := context.Background()
	used := fakeConnections{used: []Connection{{UID: "a", Name: "Prod API"}}}

	t.Run("refused while connections use it", func(t *testing.T) {
		store := newMemStore(t, publishedDemo)
		_, err := newTestService(store, used).Delete(ctx, "demo", ptr("t1"), false)
		var inUse *InUseError
		if !errors.As(err, &inUse) || inUse.Connections[0].Name != "Prod API" || !strings.Contains(err.Error(), "Prod API") {
			t.Fatalf("err = %v", err)
		}
		if store.saves != 0 {
			t.Fatal("deleted while in use")
		}
	})

	t.Run("forced delete reports the connections it orphaned", func(t *testing.T) {
		store := newMemStore(t, publishedDemo)
		r, err := newTestService(store, used).Delete(ctx, "demo", ptr("t1"), true)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := store.registry(t).Manifests["demo"]; ok {
			t.Fatal("manifest still stored")
		}
		want := Change{FromRevision: 1, Orphaned: used.used}
		if r.Change.Created || r.Change.FromRevision != want.FromRevision || r.Change.ToRevision != 0 ||
			len(r.Change.Orphaned) != 1 || r.Change.Orphaned[0] != want.Orphaned[0] {
			t.Fatalf("change = %+v, want %+v", r.Change, want)
		}
	})

	t.Run("forced delete needs the connection lookup", func(t *testing.T) {
		store := newMemStore(t, publishedDemo)
		_, err := newTestService(store, fakeConnections{err: errors.New("down")}).Delete(ctx, "demo", ptr("t1"), true)
		if err == nil || !strings.Contains(err.Error(), "down") || store.saves != 0 {
			t.Fatalf("err = %v, saves = %d", err, store.saves)
		}
	})

	t.Run("forced delete still checks the tag", func(t *testing.T) {
		store := newMemStore(t, publishedDemo)
		_, err := newTestService(store, used).Delete(ctx, "demo", ptr("old"), true)
		var conflict *ConflictError
		if !errors.As(err, &conflict) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("connection lookup failure stops the delete", func(t *testing.T) {
		store := newMemStore(t, publishedDemo)
		_, err := newTestService(store, fakeConnections{err: errors.New("down")}).Delete(ctx, "demo", ptr("t1"), false)
		if err == nil || store.saves != 0 {
			t.Fatalf("err = %v, saves = %d", err, store.saves)
		}
	})
}

func TestServiceStoreFailures(t *testing.T) {
	ctx := context.Background()
	raw := json.RawMessage(validManifestJSON)
	store := newMemStore(t, publishedDemo)
	store.loadErr = errors.New("unreachable")
	if _, err := newTestService(store, fakeConnections{}).Publish(ctx, "demo", raw, ptr("t1"), ""); err == nil {
		t.Fatal("expected the load failure")
	}
	store = newMemStore(t, publishedDemo)
	store.saveErr = errors.New("refused")
	if _, err := newTestService(store, fakeConnections{}).Publish(ctx, "demo", raw, ptr("t1"), ""); err == nil {
		t.Fatal("expected the save failure")
	}
	store = newMemStore(t, `{"manifests":[]}`)
	if _, err := newTestService(store, fakeConnections{}).Load(ctx); err == nil {
		t.Fatal("expected a decode failure")
	}
}

// Concurrent writers that read the same tag: exactly one wins (REG-FR-07).
func TestServiceConcurrentWritersOneWins(t *testing.T) {
	ctx := context.Background()
	store := newMemStore(t, publishedDemo)
	svc := NewService(store, fakeConnections{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins, conflicts := 0, 0
	for range 8 {
		wg.Go(func() {
			_, err := svc.SaveDraft(ctx, "demo", json.RawMessage(validManifestJSON), ptr("t1"), "")
			mu.Lock()
			defer mu.Unlock()
			var conflict *ConflictError
			switch {
			case err == nil:
				wins++
			case errors.As(err, &conflict):
				conflicts++
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if wins != 1 || conflicts != 7 {
		t.Fatalf("wins = %d, conflicts = %d", wins, conflicts)
	}
}

func TestDecodeUpgradesVersionedEntries(t *testing.T) {
	r, err := decode(json.RawMessage(`{"manifests":{"old":{"versions":[
		{"version":1,"manifest":{"v":1},"publishedAt":"a"},
		{"version":2,"manifest":{"v":2},"publishedAt":"b","publishedBy":"x"}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	e := r.Manifests["old"]
	if e.Name != "old" || e.Current.Revision != 2 || e.Current.PublishedBy != "x" || len(e.History) != 1 || e.History[0].Revision != 1 {
		t.Fatalf("unexpected entry: %+v", e)
	}
	empty, err := decode(nil)
	if err != nil || len(empty.Manifests) != 0 {
		t.Fatalf("empty registry: %+v, %v", empty, err)
	}
}

// A published revision records what it changed from the one before it, and
// the write reports the same summary for the audit log (AUD-FR-01).
func TestPublishRecordsChangeSummary(t *testing.T) {
	ctx := context.Background()
	unreadable := `{"manifests":{"demo":{"name":"demo","etag":"t1","current":{"revision":1,"manifest":"not a manifest","publishedAt":"2026-01-01T00:00:00Z"},"history":[]}}}`
	tests := []struct {
		name         string
		registry     string
		etag         *string
		manifest     string
		wantBreaking []string
		wantChanges  []string
	}{
		{"first publish", `{}`, nil, validManifestJSON, []string{}, []string{"First publish"}},
		{"identical manifest", publishedDemo, ptr("t1"), validManifestJSON, []string{}, []string{}},
		{"query replaced", publishedDemo, ptr("t1"),
			`{"url":{"type":"input"},"queries":[{"id":"orders","request":{"path":"/orders"}}]}`,
			[]string{`Query "items" removed: panels and alerts using it will fail`}, []string{`Query "orders" added`}},
		{"unreadable previous revision", unreadable, ptr("t1"), validManifestJSON, []string{}, []string{unreadablePrevious}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newMemStore(t, tt.registry)
			r, err := newTestService(store, fakeConnections{}).Publish(ctx, "demo", json.RawMessage(tt.manifest), tt.etag, "alice")
			if err != nil {
				t.Fatal(err)
			}
			stored := store.registry(t).Manifests["demo"].Current.Summary
			if stored == nil || r.Change.Summary == nil {
				t.Fatalf("summary stored = %v, reported = %v; want both", stored, r.Change.Summary)
			}
			if fmt.Sprint(stored.Breaking) != fmt.Sprint(tt.wantBreaking) || fmt.Sprint(stored.Changes) != fmt.Sprint(tt.wantChanges) {
				t.Fatalf("summary = %+v, want breaking %q, changes %q", *stored, tt.wantBreaking, tt.wantChanges)
			}
			if fmt.Sprint(*r.Change.Summary) != fmt.Sprint(*stored) {
				t.Fatalf("reported summary %+v differs from stored %+v", *r.Change.Summary, *stored)
			}
		})
	}
}

func TestHistoryKeepsEachRevisionsSummary(t *testing.T) {
	ctx := context.Background()
	store := newMemStore(t, `{}`)
	svc := newTestService(store, fakeConnections{})
	first, err := svc.Publish(ctx, "demo", json.RawMessage(validManifestJSON), nil, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Publish(ctx, "demo", json.RawMessage(validManifestJSON), ptr(first.Manifests["demo"].Etag), "bob"); err != nil {
		t.Fatal(err)
	}
	e := store.registry(t).Manifests["demo"]
	if got := e.History[0].Summary; got == nil || fmt.Sprint(got.Changes) != "[First publish]" {
		t.Fatalf("history[0] summary = %+v, want the first publish", got)
	}
	if got := e.Current.Summary; got == nil || len(got.Changes)+len(got.Breaking) != 0 {
		t.Fatalf("current summary = %+v, want no changes", got)
	}
}

// Revisions saved by earlier builds have no summary and still decode.
func TestDecodeRevisionWithoutSummary(t *testing.T) {
	r, err := decode(json.RawMessage(publishedDemo))
	if err != nil {
		t.Fatal(err)
	}
	if s := r.Manifests["demo"].Current.Summary; s != nil {
		t.Fatalf("summary = %+v, want none", s)
	}
}
