package router

import (
	"context"
	"net/http"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/instancemgmt"
)

// named is an instance that records which handler served a call.
type named struct{ name string }

type fullInstance struct{ named }

func (f *fullInstance) QueryData(context.Context, *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	return &backend.QueryDataResponse{Responses: backend.Responses{f.name: {}}}, nil
}

func (f *fullInstance) CheckHealth(context.Context, *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	return &backend.CheckHealthResult{Message: f.name}, nil
}

func (f *fullInstance) CallResource(_ context.Context, _ *backend.CallResourceRequest, s backend.CallResourceResponseSender) error {
	return s.Send(&backend.CallResourceResponse{Status: http.StatusOK, Body: []byte(f.name)})
}

// staticManager always returns the same instance.
type staticManager struct{ inst instancemgmt.Instance }

func (m staticManager) Get(context.Context, backend.PluginContext) (instancemgmt.Instance, error) {
	return m.inst, nil
}

type captured struct{ resp *backend.CallResourceResponse }

func (c *captured) Send(r *backend.CallResourceResponse) error { c.resp = r; return nil }

var (
	appCtx = backend.PluginContext{PluginID: AppID, AppInstanceSettings: &backend.AppInstanceSettings{}}
	dsCtx  = backend.PluginContext{PluginID: DatasourceID, DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{}}
)

func TestRoutesByPluginContext(t *testing.T) {
	h := New(staticManager{&fullInstance{named{"app"}}}, staticManager{&fullInstance{named{"ds"}}})
	ctx := context.Background()
	for _, tt := range []struct {
		pc   backend.PluginContext
		want string
	}{{appCtx, "app"}, {dsCtx, "ds"}} {
		var c captured
		if err := h.CallResource(ctx, &backend.CallResourceRequest{PluginContext: tt.pc}, &c); err != nil || string(c.resp.Body) != tt.want {
			t.Fatalf("resource for %s served by %q (%v)", tt.pc.PluginID, c.resp.Body, err)
		}
		res, err := h.CheckHealth(ctx, &backend.CheckHealthRequest{PluginContext: tt.pc})
		if err != nil || res.Message != tt.want {
			t.Fatalf("health for %s: %+v, %v", tt.pc.PluginID, res, err)
		}
	}
	q, err := h.QueryData(ctx, &backend.QueryDataRequest{PluginContext: dsCtx})
	if _, ok := q.Responses["ds"]; err != nil || !ok {
		t.Fatalf("query: %+v, %v", q, err)
	}
}

func TestInstancesWithoutAHandler(t *testing.T) {
	h := New(staticManager{&named{"app"}}, staticManager{&named{"ds"}})
	ctx := context.Background()
	if _, err := h.QueryData(ctx, &backend.QueryDataRequest{PluginContext: appCtx}); err == nil {
		t.Fatal("the app answered a query")
	}
	res, err := h.CheckHealth(ctx, &backend.CheckHealthRequest{PluginContext: appCtx})
	if err != nil || res.Status != backend.HealthStatusOk {
		t.Fatalf("health: %+v, %v", res, err)
	}
	var c captured
	if err := h.CallResource(ctx, &backend.CallResourceRequest{PluginContext: appCtx}, &c); err != nil || c.resp.Status != http.StatusNotFound || c.resp.ErrorSource != backend.ErrorSourceDownstream {
		t.Fatalf("resource: %+v, %v", c.resp, err)
	}
}

func TestRefusesCallsWithoutSettings(t *testing.T) {
	h := New(staticManager{&fullInstance{named{"app"}}}, staticManager{&fullInstance{named{"ds"}}})
	ctx := context.Background()
	empty := backend.PluginContext{PluginID: "x"}
	if _, err := h.QueryData(ctx, &backend.QueryDataRequest{PluginContext: empty}); err == nil {
		t.Fatal("query without settings was served")
	}
	if _, err := h.CheckHealth(ctx, &backend.CheckHealthRequest{PluginContext: empty}); err == nil {
		t.Fatal("health without settings was served")
	}
	if err := h.CallResource(ctx, &backend.CallResourceRequest{PluginContext: empty}, &captured{}); err == nil {
		t.Fatal("resource without settings was served")
	}
}

func TestPluginIDFromEnv(t *testing.T) {
	for env, want := range map[string]string{AppID: AppID, DatasourceID: DatasourceID, "": DatasourceID} {
		got := PluginIDFromEnv(func(string) string { return env })
		if got != want {
			t.Fatalf("env %q: got %q, want %q", env, got, want)
		}
	}
}
