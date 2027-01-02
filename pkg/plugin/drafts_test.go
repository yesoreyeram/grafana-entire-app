package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// draftSource is a registry with a published manifest and a draft. It counts
// draft resolutions, so a test can tell that a refused draft was never even
// resolved.
type draftSource struct {
	published, draft *manifest.Manifest
	draftReads       *atomic.Int32
}

func (s draftSource) Resolve(_ context.Context, _ string, draft bool) (Resolved, error) {
	if draft {
		s.draftReads.Add(1)
		return Resolved{Manifest: s.draft}, nil
	}
	return Resolved{Manifest: s.published, Revision: 2}, nil
}

// draftDS is a connection whose manifest has a published revision and a
// draft. Their only query calls /published or /draft, and the returned
// counter counts the upstream calls to /draft.
func draftDS(t *testing.T) (*Datasource, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	var draftCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/draft" {
			draftCalls.Add(1)
		}
		_, _ = w.Write([]byte(`[{"path":"` + r.URL.Path + `"}]`))
	}))
	t.Cleanup(srv.Close)
	ds := newDS(t, srv.URL, map[string]any{}, nil)
	var draftReads atomic.Int32
	ds.source = draftSource{
		published:  mustManifest(t, `{"name":"demo","queries":[{"id":"q","request":{"path":"/published"}}]}`),
		draft:      mustManifest(t, `{"name":"demo","queries":[{"id":"q","request":{"path":"/draft"}}]}`),
		draftReads: &draftReads,
	}
	return ds, &draftReads, &draftCalls
}

// draftCallers are the callers SEC-FR-09 distinguishes. Only a registry
// editor, interactively, may use drafts.
var draftCallers = []struct {
	name      string
	user      *backend.User
	fromAlert bool
	allowed   bool
}{
	{name: "no user", user: nil},
	{name: "viewer", user: &backend.User{Login: "v", Role: "Viewer"}},
	{name: "editor", user: &backend.User{Login: "e", Role: "Editor"}},
	{name: "admin", user: registryEditor, allowed: true},
	{name: "admin's alert rule", user: registryEditor, fromAlert: true},
	{name: "alert rule without a user", user: nil, fromAlert: true},
}

func TestQueryDraftNeedsRegistryEditor(t *testing.T) {
	for _, tc := range draftCallers {
		t.Run(tc.name, func(t *testing.T) {
			ds, draftReads, draftCalls := draftDS(t)
			var headers map[string]string
			if tc.fromAlert {
				headers = map[string]string{backend.FromAlertHeaderName: "true"}
			}

			res := runAs(t, ds, tc.user, headers, `{"queryId":"q","draft":true}`)

			if tc.allowed {
				if res.Error != nil || draftCalls.Load() != 1 {
					t.Fatalf("want the draft to run, got %+v (draft calls %d)", res, draftCalls.Load())
				}
				return
			}
			if res.Status != backend.StatusForbidden || res.ErrorSource != backend.ErrorSourceDownstream {
				t.Fatalf("want a downstream 403, got status %d from %q: %v", res.Status, res.ErrorSource, res.Error)
			}
			if res.Error == nil || res.Error.Error() != draftRefusedMessage {
				t.Errorf("error = %v, want %q", res.Error, draftRefusedMessage)
			}
			if draftReads.Load() != 0 || draftCalls.Load() != 0 {
				t.Errorf("a refused draft was resolved %d times and called upstream %d times", draftReads.Load(), draftCalls.Load())
			}
		})
	}
}

func TestPublishedQueryRunsForEveryCaller(t *testing.T) {
	for _, tc := range draftCallers {
		t.Run(tc.name, func(t *testing.T) {
			ds, draftReads, _ := draftDS(t)
			var headers map[string]string
			if tc.fromAlert {
				headers = map[string]string{backend.FromAlertHeaderName: "true"}
			}
			res := runAs(t, ds, tc.user, headers, `{"queryId":"q"}`)
			if res.Error != nil || len(res.Frames) != 1 || draftReads.Load() != 0 {
				t.Fatalf("published query: %+v (draft reads %d)", res, draftReads.Load())
			}
		})
	}
}

func TestDraftRefusalDoesNotFailOtherQueries(t *testing.T) {
	ds, _, _ := draftDS(t)
	resp, err := ds.QueryData(context.Background(), &backend.QueryDataRequest{
		PluginContext: backend.PluginContext{User: &backend.User{Login: "v", Role: "Viewer"}},
		Queries: []backend.DataQuery{
			{RefID: "A", JSON: []byte(`{"queryId":"q","draft":true}`)},
			{RefID: "B", JSON: []byte(`{"queryId":"q"}`)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Responses["A"].Status != backend.StatusForbidden {
		t.Errorf("draft query: want 403, got %+v", resp.Responses["A"])
	}
	if b := resp.Responses["B"]; b.Error != nil || len(b.Frames) != 1 {
		t.Errorf("published query lost its result: %+v", b)
	}
}

func TestManifestResourceDraftNeedsRegistryEditor(t *testing.T) {
	for _, tc := range draftCallers {
		t.Run(tc.name, func(t *testing.T) {
			ds, draftReads, _ := draftDS(t)
			req := &backend.CallResourceRequest{PluginContext: backend.PluginContext{User: tc.user}, Path: "manifest", URL: "manifest?draft=true"}
			if tc.fromAlert {
				// Resource headers arrive in canonical HTTP form.
				req.Headers = map[string][]string{"Fromalert": {"true"}}
			}

			got := callManifest(t, ds, req)

			if tc.allowed {
				if got.Status != http.StatusOK || !strings.Contains(string(got.Body), "/draft") {
					t.Fatalf("want the draft manifest, got %d %s", got.Status, got.Body)
				}
				return
			}
			if got.Status != http.StatusForbidden || got.ErrorSource != backend.ErrorSourceDownstream {
				t.Fatalf("want a downstream 403, got %d from %q", got.Status, got.ErrorSource)
			}
			var body map[string]string
			if err := json.Unmarshal(got.Body, &body); err != nil || body["message"] != draftRefusedMessage {
				t.Errorf("body = %s, want the refusal message", got.Body)
			}
			if strings.Contains(string(got.Body), "/draft") || draftReads.Load() != 0 {
				t.Errorf("refused request read the draft (%d reads): %s", draftReads.Load(), got.Body)
			}
		})
	}
}

func TestManifestResourceServesPublishedToEveryCaller(t *testing.T) {
	for _, tc := range draftCallers {
		t.Run(tc.name, func(t *testing.T) {
			ds, _, _ := draftDS(t)
			got := callManifest(t, ds, &backend.CallResourceRequest{PluginContext: backend.PluginContext{User: tc.user}, Path: "manifest", URL: "manifest"})
			if got.Status != http.StatusOK || !strings.Contains(string(got.Body), "/published") {
				t.Fatalf("want the published manifest, got %d %s", got.Status, got.Body)
			}
		})
	}
}

func callManifest(t *testing.T, ds *Datasource, req *backend.CallResourceRequest) *backend.CallResourceResponse {
	t.Helper()
	var got *backend.CallResourceResponse
	sender := backend.CallResourceResponseSenderFunc(func(r *backend.CallResourceResponse) error { got = r; return nil })
	if err := ds.CallResource(context.Background(), req, sender); err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("no response sent")
	}
	return got
}

func TestWantsDraft(t *testing.T) {
	tests := map[string]bool{
		"manifest":                 false,
		"manifest?draft=true":      true,
		"manifest?x=1&draft=true":  true,
		"manifest?draft=false":     false,
		"manifest?draft=":          false,
		"/manifest?draft=true#top": true,
		"%zz?draft=true":           false,
	}
	for in, want := range tests {
		if got := wantsDraft(in); got != want {
			t.Errorf("wantsDraft(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestFromAlertHeaderMatchesAnyCase(t *testing.T) {
	tests := []struct {
		headers map[string]string
		want    bool
	}{
		{nil, false},
		{map[string]string{"FromAlert": "true"}, true},
		{map[string]string{"fromalert": "true"}, true},
		{map[string]string{"FromAlert": ""}, false},
		{map[string]string{"X-FromAlert": "true"}, false},
	}
	for _, tt := range tests {
		if got := hasHeader(tt.headers, backend.FromAlertHeaderName); got != tt.want {
			t.Errorf("hasHeader(%v) = %v, want %v", tt.headers, got, tt.want)
		}
	}
}
