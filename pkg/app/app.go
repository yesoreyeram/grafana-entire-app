// Package app is the Entire app's backend: the registry write API (REG-FR-08).
package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/instancemgmt"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/backend/resource/httpadapter"
	"github.com/yesoreyeram/grafana-entire-app/pkg/access"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/registry"
)

var (
	_ backend.CallResourceHandler   = (*App)(nil)
	_ instancemgmt.InstanceDisposer = (*App)(nil)
)

// Registry is the write side of the manifest registry.
type Registry interface {
	SaveDraft(ctx context.Context, name string, raw json.RawMessage, expected registry.Expected, user string) (*registry.Result, error)
	DiscardDraft(ctx context.Context, name string, expected registry.Expected) (*registry.Result, error)
	Publish(ctx context.Context, name string, raw json.RawMessage, expected registry.Expected, user string) (*registry.Result, error)
	Delete(ctx context.Context, name string, expected registry.Expected, force bool) (*registry.Result, error)
}

// Logger is the part of the SDK logger the app needs.
type Logger interface {
	Info(msg string, args ...any)
	Error(msg string, args ...any)
}

// App serves the app's resource calls.
type App struct {
	handler backend.CallResourceHandler
}

// registryService is shared by every app instance in the process, so its
// write lock covers all of them.
var registryService = registry.NewService(registry.NewGrafanaAPI(), registry.NewGrafanaAPI())

// NewApp is the instance factory Grafana calls when the app's settings
// change. Its instances use the process registry service and logger.
func NewApp(ctx context.Context, s backend.AppInstanceSettings) (instancemgmt.Instance, error) {
	return NewAppFactory(registryService, log.DefaultLogger)(ctx, s)
}

// NewAppFactory returns an instance factory whose apps write through reg and
// log to logger, so tests inject both (TST-NFR-02).
func NewAppFactory(reg Registry, logger Logger) func(context.Context, backend.AppInstanceSettings) (instancemgmt.Instance, error) {
	return func(context.Context, backend.AppInstanceSettings) (instancemgmt.Instance, error) {
		return New(reg, logger), nil
	}
}

// New returns an App over the given registry.
func New(reg Registry, logger Logger) *App {
	return &App{handler: httpadapter.New(newRouter(reg, logger))}
}

// CallResource serves the registry write API.
func (a *App) CallResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	return a.handler.CallResource(ctx, req, sender)
}

// Dispose has nothing to release; the registry service is process-wide.
func (a *App) Dispose() {}

// maxRequestBytes bounds a write request: one manifest plus the envelope.
const maxRequestBytes = manifest.MaxBytes + 4<<10

type writeRequest struct {
	Manifest json.RawMessage `json:"manifest"`
	// Etag is the entry tag the writer read; null when creating.
	Etag  *string `json:"etag"`
	Force bool    `json:"force"`
}

type errorBody struct {
	Message     string                `json:"message"`
	Code        string                `json:"code"`
	Exists      bool                  `json:"exists,omitempty"`
	Connections []registry.Connection `json:"connections,omitempty"`
}

type router struct {
	reg    Registry
	logger Logger
}

func newRouter(reg Registry, logger Logger) http.Handler {
	rt := &router{reg: reg, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /manifests/{name}/draft", rt.write("save-draft", func(ctx context.Context, name string, req writeRequest, user string) (*registry.Result, error) {
		return reg.SaveDraft(ctx, name, req.Manifest, req.Etag, user)
	}))
	mux.HandleFunc("POST /manifests/{name}/discard-draft", rt.write("discard-draft", func(ctx context.Context, name string, req writeRequest, _ string) (*registry.Result, error) {
		return reg.DiscardDraft(ctx, name, req.Etag)
	}))
	mux.HandleFunc("POST /manifests/{name}/publish", rt.write("publish", func(ctx context.Context, name string, req writeRequest, user string) (*registry.Result, error) {
		return reg.Publish(ctx, name, req.Manifest, req.Etag, user)
	}))
	mux.HandleFunc("POST /manifests/{name}/delete", rt.write("delete", func(ctx context.Context, name string, req writeRequest, _ string) (*registry.Result, error) {
		return reg.Delete(ctx, name, req.Etag, req.Force)
	}))
	return mux
}

type writeFunc func(ctx context.Context, name string, req writeRequest, user string) (*registry.Result, error)

// write wraps one registry write: authorization, decoding, the write itself,
// an audit log line and the response.
func (rt *router) write(action string, fn writeFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := backend.UserFromContext(r.Context())
		if !access.CanEditRegistry(user) {
			respondError(w, r, http.StatusForbidden, errorBody{Code: "forbidden",
				Message: "You need permission to change the Entire app's settings (plugins:write) to change manifests."})
			return
		}
		var req writeRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBytes)).Decode(&req); err != nil {
			respondError(w, r, http.StatusBadRequest, errorBody{Code: "invalid", Message: "The request body is not valid JSON or is too large."})
			return
		}
		name := r.PathValue("name")
		updated, err := fn(r.Context(), name, req, user.Login)
		if err != nil {
			rt.fail(w, r, action, name, user.Login, err)
			return
		}
		rt.logger.Info("Registry write", auditArgs(backend.PluginConfigFromContext(r.Context()).Namespace, action, name, user.Login, updated.Change)...)
		respond(w, http.StatusOK, updated.Registry)
	}
}

// auditArgs are the fields of a registry write's audit log line (AUD-FR-04):
// who changed which manifest in which org namespace, how, and from and to
// which published revision; a publish adds how many breaking,
// security-relevant and other changes it made (AUD-FR-01, AUTH-UI-02). They
// name connections by UID and never carry manifest or connection contents
// (AUD-NFR-02).
func auditArgs(namespace, action, name, login string, change registry.Change) []any {
	args := []any{
		"action", action,
		"namespace", namespace,
		"manifest", name,
		"user", login,
		"created", change.Created,
		"fromRevision", change.FromRevision,
		"toRevision", change.ToRevision,
	}
	if change.Summary != nil {
		args = append(args,
			"breakingChanges", len(change.Summary.Breaking),
			"securityChanges", len(change.Summary.Security),
			"otherChanges", len(change.Summary.Changes),
		)
	}
	if len(change.Orphaned) > 0 {
		uids := make([]string, len(change.Orphaned))
		for i, c := range change.Orphaned {
			uids[i] = c.UID
		}
		args = append(args, "orphanedConnections", strings.Join(uids, ","))
	}
	return args
}

// fail answers a write the registry refused. Conflicts and invalid requests
// are the caller's (downstream); any other failure is the registry's own and
// is logged here, without details in the answer.
func (rt *router) fail(w http.ResponseWriter, r *http.Request, action, name, login string, err error) {
	var conflict *registry.ConflictError
	var inUse *registry.InUseError
	var invalid *registry.InvalidError
	switch {
	case errors.As(err, &conflict):
		respondError(w, r, http.StatusConflict, errorBody{Code: "conflict", Message: err.Error(), Exists: conflict.Exists})
	case errors.As(err, &inUse):
		respondError(w, r, http.StatusConflict, errorBody{Code: "in_use", Message: err.Error(), Connections: inUse.Connections})
	case errors.As(err, &invalid):
		respondError(w, r, http.StatusBadRequest, errorBody{Code: "invalid", Message: err.Error()})
	default:
		rt.logger.Error("Registry write failed", "action", action, "manifest", name, "user", login, "error", err.Error())
		respondError(w, r, http.StatusBadGateway, errorBody{Code: "unavailable",
			Message: "The registry could not be changed. Try again; the server log has details."})
	}
}

// respondError answers with an error body. A 4xx answer is the caller's
// mistake, so it is marked as a downstream error for Grafana's plugin
// error-source metrics; a 5xx answer stays a plugin error (REL-FR-01).
func respondError(w http.ResponseWriter, r *http.Request, status int, body errorBody) {
	if status < http.StatusInternalServerError {
		markDownstream(r.Context())
	}
	respond(w, status, body)
}

// markDownstream records a downstream error source on the request context.
// The SDK's error-source middleware sets the context up before the handler
// runs; without it (a handler called directly) there is nothing to record,
// which is why the error is ignored.
func markDownstream(ctx context.Context) {
	_ = backend.WithDownstreamErrorSource(ctx)
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
