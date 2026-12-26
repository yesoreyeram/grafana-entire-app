package plugin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/config"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// recordingLogger captures registry warnings and panic errors.
type recordingLogger struct {
	mu   sync.Mutex
	msgs []string
}

func (l *recordingLogger) Warn(msg string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.msgs = append(l.msgs, fmt.Sprint(append([]any{msg}, args...)...))
}

func (l *recordingLogger) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.msgs)
}

// flakyGrafana serves the registry while healthy and 503 otherwise, counting calls.
type flakyGrafana struct {
	healthy atomic.Bool
	calls   atomic.Int32
	body    atomic.Value
}

func newFlakyGrafana(t *testing.T) (*flakyGrafana, context.Context) {
	t.Helper()
	g := &flakyGrafana{}
	g.healthy.Store(true)
	g.body.Store(`{"jsonData":{"registry":{"manifests":{"demo":{"current":{"revision":1,"manifest":` + testManifest + `}}}}}}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		g.calls.Add(1)
		if !g.healthy.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(g.body.Load().(string)))
	}))
	t.Cleanup(srv.Close)
	ctx := config.WithGrafanaConfig(context.Background(), config.NewGrafanaCfg(map[string]string{
		config.AppURL:          srv.URL,
		config.AppClientSecret: "sa-token",
	}))
	return g, ctx
}

func newTestRegistry(start time.Time) (*grafanaRegistry, *time.Time, *recordingLogger) {
	now := start
	logger := &recordingLogger{}
	reg := newGrafanaRegistry()
	reg.now = func() time.Time { return now }
	reg.logger = logger
	return reg, &now, logger
}

// REG-NFR-03: a registry outage serves the last good copy for up to staleTTL.
func TestRegistryServesLastGoodCopy(t *testing.T) {
	cases := map[string]struct {
		age       time.Duration
		wantStale bool
	}{
		"within the cache TTL, no read":    {age: cacheTTL / 2, wantStale: true},
		"just past the cache TTL":          {age: cacheTTL + time.Second, wantStale: true},
		"just inside the stale window":     {age: staleTTL - time.Second, wantStale: true},
		"at the end of the stale window":   {age: staleTTL, wantStale: false},
		"long after the stale window ends": {age: 2 * staleTTL, wantStale: false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			g, ctx := newFlakyGrafana(t)
			reg, now, logger := newTestRegistry(time.Now())
			if _, err := reg.Resolve(ctx, "demo", false); err != nil {
				t.Fatalf("first resolve: %v", err)
			}
			g.healthy.Store(false)
			*now = now.Add(tc.age)

			m, err := reg.Resolve(ctx, "demo", false)
			if tc.wantStale {
				if err != nil || m.Manifest == nil || m.Manifest.Queries[0].ID != "users" {
					t.Fatalf("expected the last good copy, got %v %+v", err, m)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "503") {
				t.Fatalf("expected the registry error once the copy is too old, got %v", err)
			}
			if logger.count() != 0 {
				t.Fatalf("no stale-copy warning expected, got %d", logger.count())
			}
		})
	}
}

func TestRegistryStaleCopyWarnsAndBacksOff(t *testing.T) {
	g, ctx := newFlakyGrafana(t)
	reg, now, logger := newTestRegistry(time.Now())
	if _, err := reg.Resolve(ctx, "demo", false); err != nil {
		t.Fatalf("first resolve: %v", err)
	}
	g.healthy.Store(false)
	*now = now.Add(cacheTTL + time.Second)

	for range 5 {
		if _, err := reg.Resolve(ctx, "demo", false); err != nil {
			t.Fatalf("stale resolve: %v", err)
		}
	}
	if got := g.calls.Load(); got != 2 {
		t.Fatalf("expected one failed read then backoff (2 calls total), got %d", got)
	}
	if logger.count() != 1 || !strings.Contains(logger.msgs[0], "last good copy") || !strings.Contains(logger.msgs[0], "demo") {
		t.Fatalf("expected one warning naming the manifest, got %v", logger.msgs)
	}
	if strings.Contains(logger.msgs[0], "sa-token") {
		t.Fatal("warning must not contain the service account token")
	}

	*now = now.Add(retryBackoff)
	g.healthy.Store(true)
	if _, err := reg.Resolve(ctx, "demo", false); err != nil || g.calls.Load() != 3 {
		t.Fatalf("expected a fresh read after the backoff, calls=%d err=%v", g.calls.Load(), err)
	}
	// Recovery resets the window: a new outage has a full staleTTL again.
	g.healthy.Store(false)
	*now = now.Add(staleTTL - time.Second)
	if _, err := reg.Resolve(ctx, "demo", false); err != nil {
		t.Fatalf("expected the refreshed copy during a new outage: %v", err)
	}
}

func TestRegistryNoFallbackForDraftsOrMissingManifests(t *testing.T) {
	g, ctx := newFlakyGrafana(t)
	reg, now, _ := newTestRegistry(time.Now())
	if _, err := reg.Resolve(ctx, "demo", false); err != nil {
		t.Fatalf("first resolve: %v", err)
	}

	g.healthy.Store(false)
	if _, err := reg.Resolve(ctx, "demo", true); err == nil {
		t.Fatal("drafts must never come from the last good copy")
	}

	// A registry that is readable but no longer has the manifest is not an outage.
	g.healthy.Store(true)
	g.body.Store(`{"jsonData":{"registry":{"manifests":{}}}}`)
	*now = now.Add(cacheTTL + time.Second)
	if _, err := reg.Resolve(ctx, "demo", false); err == nil || !strings.Contains(err.Error(), "not in the registry") {
		t.Fatalf("expected a deleted manifest to stop resolving, got %v", err)
	}
}

func TestRegistryConcurrentStaleReads(t *testing.T) {
	g, ctx := newFlakyGrafana(t)
	reg := newGrafanaRegistry()
	reg.logger = &recordingLogger{}
	var mu sync.Mutex
	now := time.Now()
	reg.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	if _, err := reg.Resolve(ctx, "demo", false); err != nil {
		t.Fatalf("first resolve: %v", err)
	}
	g.healthy.Store(false)
	mu.Lock()
	now = now.Add(cacheTTL + time.Second)
	mu.Unlock()

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := reg.Resolve(ctx, "demo", false); err != nil {
				t.Errorf("concurrent stale resolve: %v", err)
			}
		})
	}
	wg.Wait()
}

// gatedGrafana serves the registry only once release is closed, so tests can
// pile up concurrent cache misses behind one in-flight read.
func gatedGrafana(t *testing.T, healthy bool) (*atomic.Int32, chan struct{}, chan struct{}, context.Context) {
	t.Helper()
	var calls atomic.Int32
	started := make(chan struct{}, 100)
	release := make(chan struct{})
	body := `{"jsonData":{"registry":{"manifests":{"demo":{"current":{"revision":1,"manifest":` + testManifest + `}}}}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		started <- struct{}{}
		<-release
		if !healthy {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	ctx := config.WithGrafanaConfig(context.Background(), config.NewGrafanaCfg(map[string]string{
		config.AppURL:          srv.URL,
		config.AppClientSecret: "sa-token",
	}))
	return &calls, started, release, ctx
}

// resolveConcurrently starts n published resolves of "demo" and returns their errors.
func resolveConcurrently(ctx context.Context, reg *grafanaRegistry, n int) <-chan error {
	errs := make(chan error, n)
	for range n {
		go func() {
			m, err := reg.Resolve(ctx, "demo", false)
			if err == nil && (m.Manifest == nil || m.Manifest.Queries[0].ID != "users") {
				err = fmt.Errorf("unexpected manifest %+v", m)
			}
			errs <- err
		}()
	}
	return errs
}

// waitForFlight gives the other goroutines time to join the in-flight read.
func waitForFlight(t *testing.T, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no registry read started")
	}
	time.Sleep(50 * time.Millisecond)
}

// SCL-FR-01, REG-NFR-05: concurrent misses for one manifest share one registry read.
func TestRegistryConcurrentMissesShareOneRead(t *testing.T) {
	const callers = 20
	cases := map[string]struct {
		warm    bool // a good copy is cached and has gone stale
		healthy bool
		wantErr bool
	}{
		"cold cache, registry healthy":          {healthy: true},
		"cold cache, registry down":             {healthy: false, wantErr: true},
		"stale copy, registry down serves copy": {warm: true, healthy: false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			calls, started, release, ctx := gatedGrafana(t, tc.healthy)
			reg, now, _ := newTestRegistry(time.Now())
			if tc.warm {
				reg.store("demo", cached{m: Resolved{Manifest: mustParse(t, testManifest)}, fetched: *now})
				*now = now.Add(cacheTTL + time.Second)
			}
			errs := resolveConcurrently(ctx, reg, callers)
			waitForFlight(t, started)
			close(release)
			for range callers {
				err := <-errs
				if tc.wantErr != (err != nil) {
					t.Fatalf("wantErr=%v, got %v", tc.wantErr, err)
				}
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("expected 1 registry read for %d concurrent misses, got %d", callers, got)
			}
		})
	}
}

// A caller that goes away returns at once; the shared read carries on for the others.
func TestRegistryCancelledCallerDoesNotFailOthers(t *testing.T) {
	calls, started, release, ctx := gatedGrafana(t, true)
	reg, _, _ := newTestRegistry(time.Now())

	first, cancel := context.WithCancel(ctx)
	firstErr := make(chan error, 1)
	go func() {
		_, err := reg.Resolve(first, "demo", false)
		firstErr <- err
	}()
	waitForFlight(t, started)
	others := resolveConcurrently(ctx, reg, 3)
	time.Sleep(50 * time.Millisecond)

	cancel()
	if err := <-firstErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller: expected context.Canceled, got %v", err)
	}
	close(release)
	for range 3 {
		if err := <-others; err != nil {
			t.Fatalf("other caller: %v", err)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 registry read, got %d", got)
	}
	if _, err := reg.Resolve(ctx, "demo", false); err != nil || calls.Load() != 1 {
		t.Fatalf("expected the shared read to be cached: err=%v reads=%d", err, calls.Load())
	}
}

func mustParse(t *testing.T, raw string) *manifest.Manifest {
	t.Helper()
	m, err := manifest.Parse(raw)
	if err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	return m
}
