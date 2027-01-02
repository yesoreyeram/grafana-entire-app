package plugin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// assertCancelled fails the test unless res answers a cancelled query: 499,
// downstream, and an error Grafana counts as cancelled.
func assertCancelled(t *testing.T, refID string, res backend.DataResponse) {
	t.Helper()
	if res.Status != statusClientClosedRequest || res.ErrorSource != backend.ErrorSourceDownstream {
		t.Fatalf("%s: want 499 downstream, got %d %q (%v)", refID, res.Status, res.ErrorSource, res.Error)
	}
	if !errors.Is(res.Error, context.Canceled) || backend.RequestStatusFromError(res.Error) != backend.RequestStatusCancelled {
		t.Fatalf("%s: error %v is not reported as cancelled", refID, res.Error)
	}
}

func twoQueries() *backend.QueryDataRequest {
	tr := backend.TimeRange{From: time.Now().Add(-time.Hour), To: time.Now()}
	return &backend.QueryDataRequest{Queries: []backend.DataQuery{
		{RefID: "A", JSON: []byte(`{"queryId":"raw"}`), TimeRange: tr},
		{RefID: "B", JSON: []byte(`{"queryId":"raw"}`), TimeRange: tr},
	}}
}

// A cancelled request aborts the upstream call in flight and sends nothing
// for the queries that had not started (REL-FR-05).
func TestCancelStopsInFlightAndRemainingQueries(t *testing.T) {
	var hits atomic.Int32
	arrived := make(chan struct{})
	aborted := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			close(arrived)
		}
		select {
		case <-r.Context().Done():
			close(aborted)
		case <-time.After(5 * time.Second):
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-arrived
		cancel()
	}()

	resp, err := ds.QueryData(ctx, twoQueries())
	if err != nil {
		t.Fatal(err)
	}
	assertCancelled(t, "A", resp.Responses["A"])
	assertCancelled(t, "B", resp.Responses["B"])
	if n := hits.Load(); n != 1 {
		t.Fatalf("want one upstream call, got %d", n)
	}
	select {
	case <-aborted:
	case <-time.After(2 * time.Second):
		t.Fatal("the upstream call was not aborted")
	}
	if frames := resp.Responses["A"].Frames; len(frames) != 1 || frames[0].Meta == nil {
		t.Fatalf("the cancelled query keeps the summary of the request it sent, got %+v", frames)
	}
}

// A request cancelled before it starts sends nothing upstream.
func TestCancelledRequestSendsNothing(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	resp, err := ds.QueryData(ctx, twoQueries())
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"A", "B"} {
		assertCancelled(t, ref, resp.Responses[ref])
		if len(resp.Responses[ref].Frames) != 0 {
			t.Fatalf("%s: a query that never ran has no frames", ref)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("want no upstream call, got %d", n)
	}
}

// blockingSource stands in for a registry read that fails once the caller
// gives up, with an error that does not say why.
type blockingSource struct{}

func (blockingSource) Resolve(ctx context.Context, _ string, _ bool) (Resolved, error) {
	<-ctx.Done()
	return Resolved{}, &registryReadError{err: errors.New("unexpected EOF")}
}

// The caller's cancellation decides the answer, not the wording of the error
// the cut-short call returned: a registry read that failed because the
// dashboard refreshed is not a plugin fault.
func TestCancellationWinsOverTheErrorItCaused(t *testing.T) {
	ds := newDS(t, "http://127.0.0.1:1", map[string]any{}, nil)
	ds.source = blockingSource{}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)

	resp, err := ds.QueryData(ctx, twoQueries())
	if err != nil {
		t.Fatal(err)
	}
	assertCancelled(t, "A", resp.Responses["A"])
	assertCancelled(t, "B", resp.Responses["B"])
}

// A deadline is a timeout, not a cancellation (HTTP-NFR-01).
func TestDeadlineIsATimeoutNotACancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()
	ds := newDS(t, srv.URL, map[string]any{}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	resp, err := ds.QueryData(ctx, twoQueries())
	if err != nil {
		t.Fatal(err)
	}
	if res := resp.Responses["A"]; res.Status != backend.StatusTimeout || isCancelled(res) {
		t.Fatalf("want a timeout, got %d: %v", res.Status, res.Error)
	}
}

func TestCallerCancelled(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	tests := []struct {
		name string
		ctx  context.Context
		want bool
	}{
		{"live", context.Background(), false},
		{"cancelled", cancelled, true},
		{"deadline exceeded", expired, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := callerCancelled(tt.ctx); got != tt.want {
				t.Fatalf("callerCancelled = %v, want %v", got, tt.want)
			}
		})
	}
}

// Cancelled queries are logged at debug: the caller went away, nobody needs
// to act (OBS-NFR-02).
func TestCancelledQueryIsLoggedAtDebug(t *testing.T) {
	ds := newDS(t, "http://127.0.0.1:1", map[string]any{}, nil)
	logger := &levelLogger{}
	ds.logger = logger
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := ds.QueryData(ctx, twoQueries()); err != nil {
		t.Fatal(err)
	}
	logger.mu.Lock()
	defer logger.mu.Unlock()
	var n int
	for _, e := range logger.entries {
		if e.msg == "Query cancelled" {
			n++
			if e.level != "debug" || e.fields["status"] != int(statusClientClosedRequest) {
				t.Fatalf("want a debug line with status 499, got %+v", e)
			}
		}
	}
	if n != 2 {
		t.Fatalf("want two cancelled lines, got %d: %+v", n, logger.entries)
	}
}
