package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/experimental/status"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/registry"
)

// fakeRegistry records the last write and answers with err.
type fakeRegistry struct {
	call     string
	name     string
	manifest string
	etag     *string
	user     string
	force    bool
	change   registry.Change
	err      error
}

func (f *fakeRegistry) record(call, name string, raw json.RawMessage, etag registry.Expected, user string) (*registry.Result, error) {
	f.call, f.name, f.manifest, f.etag, f.user = call, name, string(raw), etag, user
	if f.err != nil {
		return nil, f.err
	}
	reg := &registry.Registry{Manifests: map[string]*registry.Entry{name: {Name: name, Etag: "new"}}}
	return &registry.Result{Registry: reg, Change: f.change}, nil
}

func (f *fakeRegistry) SaveDraft(_ context.Context, name string, raw json.RawMessage, etag registry.Expected, user string) (*registry.Result, error) {
	return f.record("draft", name, raw, etag, user)
}

func (f *fakeRegistry) DiscardDraft(_ context.Context, name string, etag registry.Expected) (*registry.Result, error) {
	return f.record("discard", name, nil, etag, "")
}

func (f *fakeRegistry) Publish(_ context.Context, name string, raw json.RawMessage, etag registry.Expected, user string) (*registry.Result, error) {
	return f.record("publish", name, raw, etag, user)
}

func (f *fakeRegistry) Delete(_ context.Context, name string, etag registry.Expected, force bool) (*registry.Result, error) {
	f.force = force
	return f.record("delete", name, nil, etag, "")
}

type recordingLogger struct {
	mu    sync.Mutex
	lines []string
}

func (l *recordingLogger) log(msg string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, _ := json.Marshal(args)
	l.lines = append(l.lines, msg+" "+string(b))
}

func (l *recordingLogger) Info(msg string, args ...any)  { l.log(msg, args...) }
func (l *recordingLogger) Error(msg string, args ...any) { l.log(msg, args...) }

type sent struct{ resp *backend.CallResourceResponse }

func (s *sent) Send(r *backend.CallResourceResponse) error {
	if s.resp == nil {
		s.resp = r
	} else {
		s.resp.Body = append(s.resp.Body, r.Body...)
	}
	return nil
}

func call(t *testing.T, a *App, role, method, path, body string) (int, map[string]any) {
	t.Helper()
	var user *backend.User
	if role != "" {
		user = &backend.User{Login: "alice", Role: role}
	}
	req := &backend.CallResourceRequest{
		PluginContext: backend.PluginContext{Namespace: "default", User: user, AppInstanceSettings: &backend.AppInstanceSettings{}},
		Method:        method,
		Path:          path,
		URL:           path,
		Body:          []byte(body),
	}
	var s sent
	if err := a.CallResource(context.Background(), req, &s); err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	_ = json.Unmarshal(s.resp.Body, &out)
	return s.resp.Status, out
}

func TestWritesReachTheRegistry(t *testing.T) {
	tests := []struct {
		path, body, wantCall string
		wantEtag             *string
		wantManifest         string
		wantForce            bool
	}{
		{"manifests/demo/draft", `{"etag":"t1","manifest":{"a":1}}`, "draft", ptr("t1"), `{"a":1}`, false},
		{"manifests/demo/discard-draft", `{"etag":"t1"}`, "discard", ptr("t1"), "", false},
		{"manifests/demo/publish", `{"etag":null,"manifest":{"a":1}}`, "publish", nil, `{"a":1}`, false},
		{"manifests/demo/delete", `{"etag":"t1","force":true}`, "delete", ptr("t1"), "", true},
	}
	for _, tt := range tests {
		t.Run(tt.wantCall, func(t *testing.T) {
			reg := &fakeRegistry{}
			logger := &recordingLogger{}
			status, body := call(t, New(reg, logger), "Admin", http.MethodPost, tt.path, tt.body)
			if status != http.StatusOK {
				t.Fatalf("status = %d, body = %v", status, body)
			}
			if reg.call != tt.wantCall || reg.name != "demo" || reg.manifest != tt.wantManifest || reg.force != tt.wantForce {
				t.Fatalf("registry got %+v", reg)
			}
			if (reg.etag == nil) != (tt.wantEtag == nil) || (reg.etag != nil && *reg.etag != *tt.wantEtag) {
				t.Fatalf("etag = %v, want %v", reg.etag, tt.wantEtag)
			}
			if tt.wantManifest != "" && reg.user != "alice" {
				t.Fatalf("write attributed to %q, want the signed-in user", reg.user)
			}
			if len(logger.lines) != 1 || !strings.Contains(logger.lines[0], `"namespace","default","manifest","demo","user","alice"`) {
				t.Fatalf("audit log = %v", logger.lines)
			}
			if body["manifests"] == nil || body["Change"] != nil {
				t.Fatalf("the response must be the registry only, got %v", body)
			}
		})
	}
}

// The audit line says what a write changed (AUD-FR-04).
func TestAuditLineRecordsTheChange(t *testing.T) {
	tests := []struct {
		name   string
		path   string
		body   string
		change registry.Change
		want   string
	}{
		{
			name:   "publish creating a manifest",
			path:   "manifests/demo/publish",
			body:   `{"etag":null,"manifest":{}}`,
			change: registry.Change{Created: true, ToRevision: 1},
			want:   `"action","publish","namespace","default","manifest","demo","user","alice","created",true,"fromRevision",0,"toRevision",1]`,
		},
		{
			name:   "publish of a new revision",
			path:   "manifests/demo/publish",
			body:   `{"etag":"t1","manifest":{}}`,
			change: registry.Change{FromRevision: 3, ToRevision: 4},
			want:   `"created",false,"fromRevision",3,"toRevision",4]`,
		},
		{
			name: "publish counts its changes, without their text (AUD-FR-01, AUD-NFR-02)",
			path: "manifests/demo/publish",
			body: `{"etag":"t1","manifest":{}}`,
			change: registry.Change{FromRevision: 3, ToRevision: 4, Summary: &manifest.ChangeSummary{
				Breaking: []string{`Query "Prod API" removed`}, Security: []string{"API key moved", "Base URL changed", "x"}, Changes: []string{"Description changed", `Query "b" added`}}},
			want: `"fromRevision",3,"toRevision",4,"breakingChanges",1,"securityChanges",3,"otherChanges",2]`,
		},
		{
			name: "forced delete names the connections it orphaned",
			path: "manifests/demo/delete",
			body: `{"etag":"t1","force":true}`,
			change: registry.Change{FromRevision: 2, Orphaned: []registry.Connection{
				{UID: "uid-a", Name: "Prod API"}, {UID: "uid-b", Name: "Staging API"}}},
			want: `"fromRevision",2,"toRevision",0,"orphanedConnections","uid-a,uid-b"]`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger := &recordingLogger{}
			status, body := call(t, New(&fakeRegistry{change: tt.change}, logger), "Admin", http.MethodPost, tt.path, tt.body)
			if status != http.StatusOK {
				t.Fatalf("status = %d, body = %v", status, body)
			}
			if len(logger.lines) != 1 || !strings.HasSuffix(logger.lines[0], tt.want) {
				t.Fatalf("audit log = %v, want suffix %s", logger.lines, tt.want)
			}
			if strings.Contains(logger.lines[0], "Prod API") {
				t.Fatal("the audit line must name connections by UID only")
			}
		})
	}
}

func TestWritesNeedAdmin(t *testing.T) {
	for _, role := range []string{"", "Viewer", "Editor", "None"} {
		reg := &fakeRegistry{}
		status, body := call(t, New(reg, &recordingLogger{}), role, http.MethodPost, "manifests/demo/publish", `{"etag":null,"manifest":{}}`)
		if status != http.StatusForbidden || body["code"] != "forbidden" || reg.call != "" {
			t.Fatalf("role %q: status %d, body %v, call %q", role, status, body, reg.call)
		}
	}
}

func TestWriteErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"conflict", &registry.ConflictError{Manifest: "demo", Exists: true}, http.StatusConflict, "conflict"},
		{"in use", &registry.InUseError{Manifest: "demo", Connections: []registry.Connection{{UID: "a", Name: "Prod"}}}, http.StatusConflict, "in_use"},
		{"invalid", &registry.InvalidError{Reason: "manifest has no queries"}, http.StatusBadRequest, "invalid"},
		{"store down", errors.New("dial tcp 10.0.0.1:3000: connection refused"), http.StatusBadGateway, "unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger := &recordingLogger{}
			status, body := call(t, New(&fakeRegistry{err: tt.err}, logger), "Admin", http.MethodPost, "manifests/demo/delete", `{"etag":"t1"}`)
			if status != tt.wantStatus || body["code"] != tt.wantCode {
				t.Fatalf("status %d, body %v", status, body)
			}
			if tt.wantCode == "unavailable" && strings.Contains(body["message"].(string), "10.0.0.1") {
				t.Fatal("internal error details were returned to the browser")
			}
			if tt.wantCode == "in_use" && body["connections"] == nil {
				t.Fatal("connections missing")
			}
			if tt.wantCode == "conflict" && body["exists"] != true {
				t.Fatal("exists missing")
			}
		})
	}
}

func TestBadRequests(t *testing.T) {
	a := New(&fakeRegistry{}, &recordingLogger{})
	if status, _ := call(t, a, "Admin", http.MethodPost, "manifests/demo/draft", `{not json`); status != http.StatusBadRequest {
		t.Fatalf("malformed body: status %d", status)
	}
	big := `{"etag":"t1","manifest":"` + strings.Repeat("x", manifest.MaxBytes+8<<10) + `"}`
	if status, _ := call(t, a, "Admin", http.MethodPost, "manifests/demo/draft", big); status != http.StatusBadRequest {
		t.Fatalf("oversized body: status %d", status)
	}
	if status, _ := call(t, a, "Admin", http.MethodGet, "manifests/demo/draft", ``); status != http.StatusMethodNotAllowed {
		t.Fatalf("GET: status %d", status)
	}
	if status, _ := call(t, a, "Admin", http.MethodPost, "manifests/demo/rename", `{}`); status != http.StatusNotFound {
		t.Fatalf("unknown action: status %d", status)
	}
}

func ptr(s string) *string { return &s }

// REL-FR-01: refused writes are the caller's (downstream); a registry that
// can't be changed is a plugin error.
func TestWriteErrorSource(t *testing.T) {
	tests := []struct {
		name string
		role string
		body string
		err  error
		want backend.ErrorSource
	}{
		{"forbidden", "Viewer", `{"etag":"t1"}`, nil, backend.ErrorSourceDownstream},
		{"malformed body", "Admin", `{not json`, nil, backend.ErrorSourceDownstream},
		{"conflict", "Admin", `{"etag":"t1"}`, &registry.ConflictError{Manifest: "demo", Exists: true}, backend.ErrorSourceDownstream},
		{"in use", "Admin", `{"etag":"t1"}`, &registry.InUseError{Manifest: "demo"}, backend.ErrorSourceDownstream},
		{"invalid", "Admin", `{"etag":"t1"}`, &registry.InvalidError{Reason: "no queries"}, backend.ErrorSourceDownstream},
		{"store down", "Admin", `{"etag":"t1"}`, errors.New("connection refused"), backend.ErrorSourcePlugin},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := status.InitSource(context.Background())
			req := &backend.CallResourceRequest{
				PluginContext: backend.PluginContext{User: &backend.User{Login: "alice", Role: tt.role}, AppInstanceSettings: &backend.AppInstanceSettings{}},
				Method:        http.MethodPost,
				Path:          "manifests/demo/delete",
				URL:           "manifests/demo/delete",
				Body:          []byte(tt.body),
			}
			if err := New(&fakeRegistry{err: tt.err}, &recordingLogger{}).CallResource(ctx, req, &sent{}); err != nil {
				t.Fatal(err)
			}
			if got := backend.ErrorSourceFromContext(ctx); got != tt.want {
				t.Fatalf("error source = %q, want %q", got, tt.want)
			}
		})
	}
}

// TST-NFR-02: the factory's instances write through the injected registry
// and log to the injected logger.
func TestAppFactoryUsesInjectedRegistryAndLogger(t *testing.T) {
	reg := &fakeRegistry{}
	logger := &recordingLogger{}
	inst, err := NewAppFactory(reg, logger)(context.Background(), backend.AppInstanceSettings{})
	if err != nil {
		t.Fatal(err)
	}
	a, ok := inst.(*App)
	if !ok {
		t.Fatalf("instance is %T, want *App", inst)
	}
	if status, body := call(t, a, "Admin", http.MethodPost, "manifests/demo/discard-draft", `{"etag":"t1"}`); status != http.StatusOK {
		t.Fatalf("status = %d, body = %v", status, body)
	}
	if reg.call != "discard" || len(logger.lines) != 1 {
		t.Errorf("registry call %q, audit lines %v; want the write and its audit line on the injected deps", reg.call, logger.lines)
	}
}

// The production factory returns an app over the process registry service.
func TestNewAppReturnsAnApp(t *testing.T) {
	inst, err := NewApp(context.Background(), backend.AppInstanceSettings{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := inst.(*App); !ok {
		t.Fatalf("instance is %T, want *App", inst)
	}
}
