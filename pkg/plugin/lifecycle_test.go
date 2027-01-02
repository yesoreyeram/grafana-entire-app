package plugin

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

var sqlSettings = map[string]any{"host": "db.example.com", "database": "shop", "username": "reader"}

// withConnections gives one test its own set of live connections, so
// Shutdown only sees the connections that test created.
func withConnections(t *testing.T) *connectionSet {
	t.Helper()
	prev := connections
	connections = newConnectionSet()
	t.Cleanup(func() { connections = prev })
	return connections
}

func (s *connectionSet) has(d *Datasource) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.live[d]
	return ok
}

// A connection is tracked from creation until it is disposed (REL-NFR-02).
func TestConnectionTrackedUntilDisposed(t *testing.T) {
	set := withConnections(t)
	ds := newDS(t, "", map[string]any{}, nil)
	if !set.has(ds) {
		t.Fatal("a new connection is not tracked")
	}
	ds.Dispose()
	if set.has(ds) {
		t.Error("a disposed connection is still tracked")
	}
}

// Dispose is safe to call twice (instance manager and Shutdown) and on a
// connection whose settings failed to load.
func TestDisposeIsIdempotent(t *testing.T) {
	cases := []struct {
		name string
		ds   *Datasource
	}{
		{"configured", newDS(t, "", map[string]any{}, nil)},
		{"bare", &Datasource{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.ds.Dispose()
			c.ds.Dispose()
		})
	}
}

// A disposed connection never opens a pool again, so a query still running
// on a replaced instance can't leak one (SCL-FR-02).
func TestDisposedConnectionOpensNoPool(t *testing.T) {
	ds := newDS(t, "", sqlSettings, nil)
	m := mustManifest(t, sqlTestManifest)
	if _, err := ds.sqlDB(m); err != nil {
		t.Fatal(err)
	}
	ds.Dispose()
	db, err := ds.sqlDB(m)
	if !errors.Is(err, errConnectionClosed) || db != nil {
		t.Fatalf("sqlDB after Dispose = %v, %v; want errConnectionClosed", db, err)
	}
	if ds.sql.db != nil {
		t.Error("a pool was opened after Dispose")
	}
}

// A query on a closed connection is unavailable, not the user's mistake.
func TestQueryOnClosedConnection(t *testing.T) {
	ds := newDS(t, "", sqlSettings, nil)
	ds.source = staticSource{mustManifest(t, sqlTestManifest)}
	ds.Dispose()
	res := run(t, ds, `{"queryId":"q","params":{"id":"1"}}`)
	if res.Status != http.StatusServiceUnavailable || res.ErrorSource != backend.ErrorSourcePlugin {
		t.Fatalf("status = %v (%v), want 503 from the plugin", res.Status, res.ErrorSource)
	}
	if res.Error == nil || res.Error.Error() != errConnectionClosed.Error() {
		t.Errorf("error = %v, want the closed connection explained", res.Error)
	}
}

// Queries racing Dispose either get the pool before it is closed or are
// refused; no pool survives Dispose.
func TestDisposeRacingQueries(t *testing.T) {
	ds := newDS(t, "", sqlSettings, nil)
	m := mustManifest(t, sqlTestManifest)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { _, _ = ds.sqlDB(m) })
	}
	wg.Go(ds.Dispose)
	wg.Wait()
	ds.sql.mu.Lock()
	defer ds.sql.mu.Unlock()
	if ds.sql.db != nil || !ds.sql.closed {
		t.Error("a pool survived Dispose")
	}
}

// Shutdown closes every live connection's pool and reports how many it
// closed; a second Shutdown has nothing left to close (REL-NFR-02).
func TestShutdownClosesEveryConnection(t *testing.T) {
	withConnections(t)
	m := mustManifest(t, sqlTestManifest)
	live := []*Datasource{newDS(t, "", sqlSettings, nil), newDS(t, "", sqlSettings, nil), newDS(t, "", map[string]any{}, nil)}
	for _, ds := range live[:2] {
		if _, err := ds.sqlDB(m); err != nil {
			t.Fatal(err)
		}
	}
	n, err := Shutdown(context.Background())
	if err != nil || n != len(live) {
		t.Fatalf("Shutdown = %d, %v; want %d, nil", n, err, len(live))
	}
	for i, ds := range live {
		if ds.sql.db != nil || !ds.sql.closed {
			t.Errorf("connection %d is still open", i)
		}
	}
	if n, err := Shutdown(context.Background()); n != 0 || err != nil {
		t.Errorf("second Shutdown = %d, %v; want 0, nil", n, err)
	}
}

// Shutdown gives up at its deadline when a pool takes too long to close.
func TestShutdownHonoursDeadline(t *testing.T) {
	withConnections(t)
	ds := newDS(t, "", map[string]any{}, nil)
	ds.sql.mu.Lock() // a pool busy closing: Dispose blocks until released
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	n, err := Shutdown(ctx)
	ds.sql.mu.Unlock()
	if n != 1 || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown = %d, %v; want 1 and the deadline", n, err)
	}
	waitFor(t, func() bool { // the release lets Dispose finish
		ds.sql.mu.Lock()
		defer ds.sql.mu.Unlock()
		return ds.sql.closed
	})
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
