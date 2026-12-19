package plugin

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// errConnectionClosed refuses work on a connection that was disposed: its
// settings changed or the plugin is stopping. Opening a pool then would leak
// it, since nothing closes a disposed connection again (SCL-FR-02).
var errConnectionClosed = errors.New("this connection was closed because its settings changed or Grafana is stopping: run the query again")

// connections holds every live connection of this plugin process, so Shutdown
// can release them (REL-NFR-02).
var connections = newConnectionSet()

// connectionSet tracks live connections. A connection joins when it is
// created and leaves when it is disposed.
type connectionSet struct {
	mu   sync.Mutex
	live map[*Datasource]struct{}
}

func newConnectionSet() *connectionSet {
	return &connectionSet{live: map[*Datasource]struct{}{}}
}

func (s *connectionSet) add(d *Datasource) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.live[d] = struct{}{}
}

func (s *connectionSet) remove(d *Datasource) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.live, d)
}

// snapshot lists the live connections without holding the lock while they
// are disposed, since Dispose removes itself from the set.
func (s *connectionSet) snapshot() []*Datasource {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Datasource, 0, len(s.live))
	for d := range s.live {
		out = append(out, d)
	}
	return out
}

// closeAll disposes every live connection and reports how many it closed.
// Closing a SQL pool waits for its running statements, so it gives up when
// ctx ends; the process exit then drops what is left.
func (s *connectionSet) closeAll(ctx context.Context) (int, error) {
	live := s.snapshot()
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for _, d := range live {
			wg.Go(d.Dispose)
		}
		wg.Wait()
	}()
	select {
	case <-done:
		return len(live), nil
	case <-ctx.Done():
		return len(live), fmt.Errorf("closing %d connections: %w", len(live), ctx.Err())
	}
}

// Shutdown closes every connection of this process: idle HTTP connections and
// SQL pools (REL-NFR-02). main calls it once Grafana has stopped the plugin.
func Shutdown(ctx context.Context) (int, error) {
	return connections.closeAll(ctx)
}
