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
	err      error
}

func (f *fakeRegistry) record(call, name string, raw json.RawMessage, etag registry.Expected, user string) (*registry.Registry, error) {
	f.call, f.name, f.manifest, f.etag, f.user = call, name, string(raw), etag, user
	if f.err != nil {
		return nil, f.err
	}
	return &registry.Registry{Manifests: map[string]*registry.Entry{name: {Name: name, Etag: "new"}}}, nil
}

func (f *fakeRegistry) SaveDraft(_ context.Context, name string, raw json.RawMessage, etag registry.Expected, user string) (*registry.Registry, error) {
	return f.record("draft", name, raw, etag, user)
}

func (f *fakeRegistry) DiscardDraft(_ context.Context, name string, etag registry.Expected) (*registry.Registry, error) {
	return f.record("discard", name, nil, etag, "")
}

func (f *fakeRegistry) Publish(_ context.Context, name string, raw json.RawMessage, etag registry.Expected, user string) (*registry.Registry, error) {
	return f.record("publish", name, raw, etag, user)
}

func (f *fakeRegistry) Delete(_ context.Context, name string, etag registry.Expected, force bool) (*registry.Registry, error) {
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
