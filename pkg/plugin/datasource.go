package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/instancemgmt"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

var (
	_ backend.QueryDataHandler      = (*Datasource)(nil)
	_ backend.CheckHealthHandler    = (*Datasource)(nil)
	_ instancemgmt.InstanceDisposer = (*Datasource)(nil)
)

// NewDatasource creates one instance: its settings plus the manifest it runs.
// A broken manifest doesn't fail creation; queries and "Save & test" report it.
func NewDatasource(_ context.Context, s backend.DataSourceInstanceSettings) (instancemgmt.Instance, error) {
	ds := &Datasource{client: &http.Client{Timeout: 30 * time.Second}}
	ds.settings, ds.err = models.LoadPluginSettings(s)
	if ds.err == nil {
		ds.manifest, ds.err = manifest.Parse(ds.settings.Manifest)
	}
	return ds, nil
}

// Datasource is one configured instance of a manifest.
type Datasource struct {
	settings *models.PluginSettings
	manifest *manifest.Manifest
	client   *http.Client
	err      error
}

// Dispose is called when settings change and a new instance replaces this one.
func (d *Datasource) Dispose() { d.client.CloseIdleConnections() }

type queryModel struct {
	QueryID string         `json:"queryId"`
	Params  map[string]any `json:"params"`
}

// QueryData runs every query. Panels, alert rules and recorded queries all
// arrive here, so they all go through the same backend path.
func (d *Datasource) QueryData(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	response := backend.NewQueryDataResponse()
	for _, q := range req.Queries {
		response.Responses[q.RefID] = d.query(ctx, q)
	}
	return response, nil
}

func (d *Datasource) query(ctx context.Context, q backend.DataQuery) backend.DataResponse {
	if d.err != nil {
		return backend.ErrDataResponse(backend.StatusBadRequest, d.err.Error())
	}
	var qm queryModel
	if err := json.Unmarshal(q.JSON, &qm); err != nil {
		return backend.ErrDataResponse(backend.StatusBadRequest, "query JSON: "+err.Error())
	}
	qt, ok := d.manifest.Query(qm.QueryID)
	if !ok {
		return backend.ErrDataResponse(backend.StatusBadRequest, fmt.Sprintf("unknown query %q", qm.QueryID))
	}
	params := map[string]any{}
	for _, p := range qt.Params {
		if p.Default != nil {
			params[p.Key] = p.Default
		}
	}
	for k, v := range qm.Params {
		params[k] = v
	}
	v := vars{params: params, settings: d.settings, from: q.TimeRange.From, to: q.TimeRange.To}

	req, err := buildRequest(ctx, d.manifest, &qt.Request, v)
	if err != nil {
		return backend.ErrDataResponse(backend.StatusBadRequest, err.Error())
	}
	body, err := doJSON(d.client, req)
	if err != nil {
		return backend.ErrDataResponseWithSource(backend.StatusBadGateway, backend.ErrorSourceDownstream, err.Error())
	}
	frame, err := toFrame(qt.ID, qt.Frame, body)
	if err != nil {
		return backend.ErrDataResponse(backend.StatusBadRequest, err.Error())
	}
	frame.RefID = q.RefID
	frame.SetMeta(&data.FrameMeta{
		ExecutedQueryString: req.Method + " " + d.redact(req.URL.String()),
		Custom:              map[string]any{"manifest": d.settings.ManifestRef},
	})
	return backend.DataResponse{Frames: data.Frames{frame}}
}

// redact hides secrets (API keys, tokens, secret connection fields) from the query inspector.
func (d *Datasource) redact(s string) string {
	secrets := []string{d.settings.APIKey, d.settings.Token, d.settings.Password}
	for _, v := range d.settings.SecretConfig {
		secrets = append(secrets, v)
	}
	for _, v := range secrets {
		if len(v) >= 3 {
			s = strings.ReplaceAll(s, url.QueryEscape(v), "***")
			s = strings.ReplaceAll(s, url.PathEscape(v), "***")
			s = strings.ReplaceAll(s, v, "***")
		}
	}
	return s
}

// CheckHealth backs "Save & test": it parses the manifest and, if the manifest
// declares a health request, sends it.
func (d *Datasource) CheckHealth(ctx context.Context, _ *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	if d.err != nil {
		return &backend.CheckHealthResult{Status: backend.HealthStatusError, Message: d.err.Error()}, nil
	}
	if d.manifest.Health == nil {
		return &backend.CheckHealthResult{
			Status:  backend.HealthStatusOk,
			Message: fmt.Sprintf("Manifest %s loaded with %d queries (no health request declared).", d.ref(), len(d.manifest.Queries)),
		}, nil
	}
	now := time.Now()
	req, err := buildRequest(ctx, d.manifest, d.manifest.Health, vars{params: map[string]any{}, settings: d.settings, from: now.Add(-time.Hour), to: now})
	if err != nil {
		return &backend.CheckHealthResult{Status: backend.HealthStatusError, Message: err.Error()}, nil
	}
	if _, err := doJSON(d.client, req); err != nil {
		return &backend.CheckHealthResult{Status: backend.HealthStatusError, Message: err.Error()}, nil
	}
	return &backend.CheckHealthResult{Status: backend.HealthStatusOk, Message: fmt.Sprintf("Connected to %s using manifest %s", req.URL.Host, d.ref())}, nil
}

func (d *Datasource) ref() string {
	if d.settings.ManifestRef != "" {
		return d.settings.ManifestRef
	}
	return d.manifest.Name
}
