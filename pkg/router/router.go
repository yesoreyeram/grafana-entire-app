// Package router lets one executable serve the Entire app and its nested
// datasource. Grafana starts a process per plugin and sends each call with the
// plugin context of the plugin it is for: app calls carry app settings,
// datasource calls carry datasource settings.
package router

import (
	"context"
	"fmt"
	"net/http"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/instancemgmt"
	"github.com/yesoreyeram/grafana-entire-app/pkg/registry"
)

const (
	// AppID is the Entire app.
	AppID = registry.AppID
	// DatasourceID is the nested Entire connection datasource.
	DatasourceID = registry.DatasourceType
)

// PluginIDFromEnv names the plugin this process was started for. Grafana sets
// GF_PLUGIN_APP_CLIENT_ID to the plugin ID for plugins that declare "iam",
// which both do. The ID only names logs and traces; calls are routed by their
// plugin context.
func PluginIDFromEnv(getenv func(string) string) string {
	if id := getenv("GF_PLUGIN_APP_CLIENT_ID"); id == AppID {
		return AppID
	}
	return DatasourceID
}

// Instances returns the instance for a plugin context; an
// instancemgmt.InstanceManager is one.
type Instances interface {
	Get(ctx context.Context, pc backend.PluginContext) (instancemgmt.Instance, error)
}

// Handler routes each call to the app or the datasource instance.
type Handler struct {
	app        Instances
	datasource Instances
}

// New returns a Handler over the app and datasource instance managers.
func New(app, datasource Instances) *Handler {
	return &Handler{app: app, datasource: datasource}
}

func (h *Handler) instance(ctx context.Context, pc backend.PluginContext) (instancemgmt.Instance, error) {
	switch {
	case pc.DataSourceInstanceSettings != nil:
		return h.datasource.Get(ctx, pc)
	case pc.AppInstanceSettings != nil:
		return h.app.Get(ctx, pc)
	default:
		return nil, fmt.Errorf("call for plugin %q has neither app nor datasource settings", pc.PluginID)
	}
}

// QueryData runs datasource queries.
func (h *Handler) QueryData(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	inst, err := h.instance(ctx, req.PluginContext)
	if err != nil {
		return nil, err
	}
	if q, ok := inst.(backend.QueryDataHandler); ok {
		return q.QueryData(ctx, req)
	}
	return nil, fmt.Errorf("plugin %q does not run queries", req.PluginContext.PluginID)
}

// CheckHealth checks a datasource; the app reports healthy.
func (h *Handler) CheckHealth(ctx context.Context, req *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	inst, err := h.instance(ctx, req.PluginContext)
	if err != nil {
		return nil, err
	}
	if c, ok := inst.(backend.CheckHealthHandler); ok {
		return c.CheckHealth(ctx, req)
	}
	return &backend.CheckHealthResult{Status: backend.HealthStatusOk, Message: "OK"}, nil
}

// CallResource serves the resource API of the app or datasource.
func (h *Handler) CallResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	inst, err := h.instance(ctx, req.PluginContext)
	if err != nil {
		return err
	}
	if c, ok := inst.(backend.CallResourceHandler); ok {
		return c.CallResource(ctx, req, sender)
	}
	return sender.Send(&backend.CallResourceResponse{Status: http.StatusNotFound, ErrorSource: backend.ErrorSourceDownstream})
}
