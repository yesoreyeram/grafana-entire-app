package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/instancemgmt"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/backend/resource/httpadapter"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/definition"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
	"github.com/yesoreyeram/grafana-entire-app/pkg/runtime"
)

var (
	_ backend.QueryDataHandler      = (*Datasource)(nil)
	_ backend.CheckHealthHandler    = (*Datasource)(nil)
	_ backend.CallResourceHandler   = (*Datasource)(nil)
	_ instancemgmt.InstanceDisposer = (*Datasource)(nil)
)

// NewDatasource builds the runtime for one datasource instance. A broken
// definition doesn't fail instance creation: queries and "Save & test" report it.
func NewDatasource(_ context.Context, s backend.DataSourceInstanceSettings) (instancemgmt.Instance, error) {
	ds := &Datasource{}
	settings, err := models.LoadPluginSettings(s)
	if err != nil {
		ds.setupErr = err
		return ds, nil
	}
	def, err := definition.Parse([]byte(settings.Definition))
	if err != nil {
		ds.setupErr = err
		return ds, nil
	}
	ds.def = def
	auth := runtime.Auth{Mode: settings.AuthMode, Token: settings.Token, HeaderName: settings.APIKeyHeader}
	if settings.AuthMode == "apiKeyHeader" {
		if settings.APIKeyHeader == "" || (definition.HeaderBlocked(settings.APIKeyHeader) && !strings.EqualFold(settings.APIKeyHeader, "authorization")) {
			ds.setupErr = fmt.Errorf("API key header name %q is not allowed", settings.APIKeyHeader)
			return ds, nil
		}
	}
	in, err := runtime.NewInstance(def, settings.URL, auth)
	if err != nil {
		ds.setupErr = err
		return ds, nil
	}
	ds.instance = in
	ds.resources = httpadapter.New(ds.routes())
	return ds, nil
}

// Datasource is one configured instance of a definition.
type Datasource struct {
	def       *definition.Definition
	instance  *runtime.Instance
	setupErr  error
	resources backend.CallResourceHandler
}

// Dispose is called when settings change and a new instance replaces this one.
func (d *Datasource) Dispose() {
	if d.instance != nil {
		d.instance.Client.CloseIdleConnections()
	}
}

type queryModel struct {
	Params map[string]any `json:"params"`
}

// QueryData runs every query in the request. Panels, alert rules and recorded
// queries all arrive here, so they share the same guardrails.
func (d *Datasource) QueryData(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	response := backend.NewQueryDataResponse()
	for _, q := range req.Queries {
		response.Responses[q.RefID] = d.query(ctx, q)
	}
	return response, nil
}

func (d *Datasource) query(ctx context.Context, q backend.DataQuery) backend.DataResponse {
	if d.setupErr != nil {
		return errorResponse(&runtime.Error{Class: runtime.ClassDefinition, Message: d.setupErr.Error()})
	}
	var qm queryModel
	if err := json.Unmarshal(q.JSON, &qm); err != nil {
		return errorResponse(&runtime.Error{Class: runtime.ClassValidation, Message: "query JSON: " + err.Error()})
	}
	if q.QueryType == "" {
		return errorResponse(&runtime.Error{Class: runtime.ClassValidation, Message: "choose a query type"})
	}
	res, err := d.instance.Run(ctx, runtime.Query{
		QueryType: q.QueryType,
		Params:    qm.Params,
		From:      q.TimeRange.From,
		To:        q.TimeRange.To,
	})
	if err != nil {
		return errorResponse(err)
	}
	meta := &data.FrameMeta{
		ExecutedQueryString: strings.Join(res.Executed, "\n"),
		Custom: map[string]any{
			"definition": fmt.Sprintf("%s@%d", d.def.Name, d.def.Version),
			"queryType":  q.QueryType,
			"requests":   len(res.Executed),
		},
	}
	for _, n := range res.Notices {
		meta.Notices = append(meta.Notices, data.Notice{Severity: data.NoticeSeverityWarning, Text: n})
	}
	res.Frame.SetMeta(meta)
	res.Frame.RefID = q.RefID
	return backend.DataResponse{Frames: data.Frames{res.Frame}}
}

// errorResponse maps an error class to a status and an error source, so
// Grafana can tell plugin errors from upstream (downstream) errors.
func errorResponse(err error) backend.DataResponse {
	var re *runtime.Error
	if !errors.As(err, &re) {
		re = &runtime.Error{Class: runtime.ClassRuntime, Message: err.Error()}
	}
	log.DefaultLogger.Debug("query failed", "class", re.Class, "rule", re.Rule, "error", re.Message)
	switch re.Class {
	case runtime.ClassUpstream:
		return backend.ErrDataResponseWithSource(backend.StatusBadGateway, backend.ErrorSourceDownstream, re.Error())
	case runtime.ClassValidation, runtime.ClassLimit:
		return backend.ErrDataResponseWithSource(backend.StatusBadRequest, backend.ErrorSourceDownstream, re.Error())
	case runtime.ClassDefinition:
		return backend.ErrDataResponseWithSource(backend.StatusBadRequest, backend.ErrorSourcePlugin, re.Error())
	default:
		return backend.ErrDataResponseWithSource(backend.StatusInternal, backend.ErrorSourcePlugin, re.Error())
	}
}

// CheckHealth backs the "Save & test" button: it reports definition problems
// first, then runs the definition's health request.
func (d *Datasource) CheckHealth(ctx context.Context, _ *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	if d.setupErr != nil {
		return &backend.CheckHealthResult{Status: backend.HealthStatusError, Message: d.setupErr.Error()}, nil
	}
	msg, err := d.instance.Health(ctx)
	if err != nil {
		return &backend.CheckHealthResult{Status: backend.HealthStatusError, Message: err.Error()}, nil
	}
	return &backend.CheckHealthResult{Status: backend.HealthStatusOk, Message: msg}, nil
}

// CallResource serves the query editor: the parsed definition and discovery results.
func (d *Datasource) CallResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	if d.setupErr != nil {
		body, _ := json.Marshal(map[string]string{"error": d.setupErr.Error()})
		return sender.Send(&backend.CallResourceResponse{Status: http.StatusBadRequest, Body: body})
	}
	return d.resources.CallResource(ctx, req, sender)
}

func (d *Datasource) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/definition", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, d.def)
	})
	mux.HandleFunc("/discovery/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "use POST"})
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/discovery/")
		var body struct {
			Params map[string]any `json:"params"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&body)
		}
		opts, err := d.instance.Discover(r.Context(), id, body.Params)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, opts)
	})
	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
