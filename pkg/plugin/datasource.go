package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/instancemgmt"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqlrun"
)

var (
	_ backend.QueryDataHandler      = (*Datasource)(nil)
	_ backend.CheckHealthHandler    = (*Datasource)(nil)
	_ backend.CallResourceHandler   = (*Datasource)(nil)
	_ instancemgmt.InstanceDisposer = (*Datasource)(nil)
)

// Registry is where connections resolve their manifest. One per plugin process;
// it caches resolved versions, which never change.
var Registry ManifestSource = newGrafanaRegistry()

// HostPolicy decides which hosts connections may call (SEC-FR-01). Server
// admins set it in grafana.ini under [plugin.yesoreyeram-entire-datasource];
// Grafana passes those keys to this process as GF_PLUGIN_* variables, so org
// admins and editors can't change it. Read once per plugin process.
var HostPolicy = netguard.Load(os.Getenv)

// errNoHostPolicy fails a connection created without a host policy, so a
// wiring mistake refuses every request instead of allowing every host.
var errNoHostPolicy = errors.New("no host policy is configured for this connection")

// Datasource is one connection.
type Datasource struct {
	uid           string
	logger        runtimeLogger
	metrics       connectionObserver // nil means no metrics
	inspect       inspectGate        // who may see upstream response details (SEC-INSP-01)
	now           func() time.Time   // the clock queries are timed with; nil means time.Now
	settings      *models.PluginSettings
	source        ManifestSource
	policy        *netguard.Policy  // the hosts requests and database dials may reach (SEC-FR-01)
	resolver      netguard.Resolver // resolves hosts before the policy checks their addresses
	client        *http.Client
	responseLimit int64
	sqlOptions    sqlrun.Options
	sql           sqlPool
	err           error
	tracker       *connectionSet // live connections of the process, for Shutdown
	disposeOnce   sync.Once
	// ignoredSecrets holds the secret fields already logged as ignored (AUTH-FR-03).
	ignoredSecrets sync.Map
}

// configure loads the settings and builds the connection's HTTP client with
// its timeout (HTTP-NFR-01) and response limit (HTTP-NFR-02).
func (d *Datasource) configure(ctx context.Context, s backend.DataSourceInstanceSettings) error {
	settings, err := models.LoadPluginSettings(s)
	if err != nil {
		return err
	}
	d.settings = settings
	timeout, err := settings.RequestTimeout()
	if err != nil {
		return err
	}
	if d.responseLimit, err = settings.ResponseLimit(); err != nil {
		return err
	}
	if d.policy == nil {
		return errNoHostPolicy
	}
	if err := d.policy.Err(); err != nil {
		return err
	}
	if d.sqlOptions, err = d.sqlOptionsFor(settings, timeout); err != nil {
		return err
	}
	client, err := newHTTPClient(ctx, s, clientConfig{
		timeout:     timeout,
		policy:      d.policy,
		resolver:    d.resolver,
		credentials: d.credentials,
		redact:      d.redact,
		report:      d.reportingTransport,
	})
	if err != nil {
		return err
	}
	d.client = client
	return nil
}

// manifest resolves this connection's manifest: the published definition, or the
// draft when the manifest editor tests unpublished changes.
func (d *Datasource) manifest(ctx context.Context, draft bool) (Resolved, error) {
	if d.err != nil {
		return Resolved{}, d.err
	}
	return d.source.Resolve(ctx, d.settings.Manifest, draft)
}

// runnable resolves the manifest and checks that this build has a runtime for
// its kind and, for sql manifests, its driver (MAN-FR-15).
func (d *Datasource) runnable(ctx context.Context, draft bool) (Resolved, error) {
	r, err := d.manifest(ctx, draft)
	if err != nil {
		return Resolved{}, err
	}
	if err := checkRuntime(r.Manifest); err != nil {
		return Resolved{}, err
	}
	return r, nil
}

// checkRuntime refuses a manifest whose kind or sql driver has no runtime in
// this build.
func checkRuntime(m *manifest.Manifest) error {
	switch {
	case m.Kind == manifest.KindHTTP:
		return nil
	case m.Kind == manifest.KindSQL && sqlrun.Supported(m.Driver):
		return nil
	case m.Kind == manifest.KindSQL:
		return fmt.Errorf("manifest %s uses the %s driver, which this version of Entire can't run yet: supported sql drivers are %s", m.Name, m.Driver, sqlrun.SupportedDrivers())
	default:
		return fmt.Errorf("manifest %s is of kind %q, which this version of Entire can't run: use http or sql", m.Name, m.Kind)
	}
}

// Dispose is called when settings change and a new instance replaces this
// one, and by Shutdown when the plugin stops (REL-NFR-02): it closes idle
// HTTP connections and the SQL pool (SQL-NFR-03). It is final and safe to call
// more than once: a disposed connection never opens a pool again (SCL-FR-02).
func (d *Datasource) Dispose() {
	d.disposeOnce.Do(func() {
		if d.tracker != nil {
			d.tracker.remove(d)
		}
		if d.client != nil {
			d.client.CloseIdleConnections()
		}
		d.sql.mu.Lock()
		defer d.sql.mu.Unlock()
		d.sql.closed = true
		d.closeSQL()
		d.log(context.Background()).Info("Connection closed", "datasourceUid", d.uid)
	})
}

type queryModel struct {
	QueryID string         `json:"queryId"`
	Params  map[string]any `json:"params"`
	// Draft runs the manifest's unpublished draft (used by the manifest editor's
	// Test tab). Only registry editors may set it (SEC-FR-09).
	Draft bool `json:"draft"`
	// Inspect asks for the upstream's response headers and body. Any user can
	// set it, so it never shows them: it only earns the notice that says where
	// they are shown (SEC-INSP-03).
	Inspect bool `json:"inspect"`
	// VariableParams lists the params whose value came from a dashboard
	// variable (set by the frontend when it resolves them). They skip only the
	// options check (MAN-FR-19): a variable can hold any value, so options are
	// never an allow-list.
	VariableParams []string `json:"variableParams"`
}

// QueryData runs every query. Panels, alert rules and recorded queries all
// arrive here, so they all go through the same backend path.
func (d *Datasource) QueryData(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	response := backend.NewQueryDataResponse()
	run := queryRun{access: queryAccess(req)}
	for _, q := range req.Queries {
		response.Responses[q.RefID] = d.safeQuery(ctx, q, run)
	}
	return response, nil
}

// safeQuery runs one query, turns a panic into an error for that query only,
// so the other queries of the request keep their results (REL-NFR-01), and
// logs (OBS-FR-01) and counts (OBS-FR-02) the outcome.
func (d *Datasource) safeQuery(ctx context.Context, q backend.DataQuery, run queryRun) (res backend.DataResponse) {
	rec := &queryRecord{refID: q.RefID}
	started := d.clock()
	defer func() {
		if r := recover(); r != nil {
			d.logPanic(ctx, "QueryData", r, "refId", q.RefID)
			res = panicResponse()
		}
		elapsed := d.clock().Sub(started)
		d.logQuery(ctx, rec, res, elapsed)
		d.observer().observeQuery(rec, res, elapsed)
		if rec.inspect != "" {
			d.observer().observeInspect(rec.inspect)
		}
	}()
	res = d.runCancellable(ctx, q, rec, run)
	if rec.inspect == inspectWithheld {
		noteInspectWithheld(res.Frames)
	}
	return res
}

// query runs one query, noting in rec what the log line reports as it
// learns it. A draft runs only if the caller may use drafts (SEC-FR-09).
func (d *Datasource) query(ctx context.Context, q backend.DataQuery, rec *queryRecord, run queryRun) backend.DataResponse {
	var qm queryModel
	if err := json.Unmarshal(q.JSON, &qm); err != nil {
		return userError(backend.StatusBadRequest, "query JSON: "+err.Error())
	}
	rec.queryID, rec.draft = qm.QueryID, qm.Draft
	if qm.Draft && !run.access.drafts() {
		return draftRefused()
	}
	r, err := d.runnable(ctx, qm.Draft)
	if err != nil {
		return classifiedError(err, err.Error())
	}
	m := r.Manifest
	rec.manifest, rec.revision, rec.kind = m.Name, r.Revision, m.Kind
	if m.Kind == manifest.KindHTTP {
		rec.inspect = run.inspectOutcome(qm.Inspect)
	}
	d.noteIgnoredSecrets(ctx, m)
	qt, ok := m.Query(qm.QueryID)
	if !ok {
		return userError(backend.StatusBadRequest, fmt.Sprintf("unknown query %q", qm.QueryID))
	}
	rec.knownQuery = true
	params, err := queryParams(qt, qm.Params)
	if err != nil {
		return userError(backend.StatusBadRequest, err.Error())
	}
	if err := checkRequiredParams(qt, params); err != nil {
		return userError(backend.StatusBadRequest, err.Error())
	}
	if err := checkParamValues(qt, params, qm.VariableParams); err != nil {
		return userError(backend.StatusBadRequest, err.Error())
	}
	v := vars{params: params, settings: d.settings, query: qt, from: q.TimeRange.From, to: q.TimeRange.To}
	if m.Kind == manifest.KindSQL {
		return d.sqlQuery(ctx, q, r, qt, v, qm.Draft)
	}

	req, err := buildRequest(ctx, m, qt.HTTPRequest(), v)
	if err != nil {
		return userError(backend.StatusBadRequest, d.redact(err.Error()))
	}
	creds := credentialsOf(m)
	ex := exchange{request: summarizeRequest(req, creds, d.redact)}
	started := d.clock()
	res, err := doJSON(d.client, req, d.responseLimit, run.quoteBody())
	ex.response = responseSummary{Status: res.status, Bytes: res.bytes, DurationMs: durationMs(d.clock().Sub(started))}
	run.inspection.record(ex, res, creds)
	rec.upstream = &ex.response
	meta := ex.meta(origin{manifest: m.Name, revision: r.Revision, draft: qm.Draft})
	if netguard.IsBlocked(err) {
		return withMeta(userError(backend.StatusForbidden, d.redact(run.upstreamMessage(err))), q.RefID, meta)
	}
	if err != nil {
		return withMeta(d.upstreamFailure(err, run), q.RefID, meta)
	}
	redactor := d.frameRedactor()
	frame, err := toFrame(qt.ID, qt.Frame, res.body, redactor.numbers)
	if err != nil {
		return withMeta(userError(backend.StatusBadRequest, d.redact(err.Error())), q.RefID, meta)
	}
	frame.RefID = q.RefID
	if frame.Meta != nil {
		meta.Notices = append(meta.Notices, frame.Meta.Notices...)
	}
	frame.SetMeta(meta)
	redactor.apply(frame)
	return backend.DataResponse{Frames: data.Frames{frame}}
}

// withMeta adds an empty frame carrying the request summary to a failed
// response, so the Test tab and the query inspector show what was sent.
func withMeta(res backend.DataResponse, refID string, meta *data.FrameMeta) backend.DataResponse {
	frame := data.NewFrame("")
	frame.RefID = refID
	frame.SetMeta(meta)
	res.Frames = data.Frames{frame}
	return res
}

// CheckHealth backs "Save & test"; a panic fails the check instead of the
// call (REL-NFR-01).
func (d *Datasource) CheckHealth(ctx context.Context, _ *backend.CheckHealthRequest) (res *backend.CheckHealthResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			d.logPanic(ctx, "CheckHealth", r)
			res, err = panicHealthResult(), nil
		}
	}()
	res, err = d.checkHealth(ctx)
	d.warnShortSecret(res)
	return res, err
}

// checkHealth resolves the published manifest, checks the connection against
// it and warns about secret fields whose readable values are ignored
// (AUTH-FR-03).
func (d *Datasource) checkHealth(ctx context.Context) (*backend.CheckHealthResult, error) {
	r, err := d.manifest(ctx, false)
	if err != nil {
		return d.unhealthy(err)
	}
	ignored := d.noteIgnoredSecrets(ctx, r.Manifest)
	res, err := d.checkManifestHealth(ctx, r.Manifest)
	warnIgnoredSecrets(res, ignored)
	return res, err
}

// checkManifestHealth sends the manifest's health request, if it declares
// one; sql connections run SELECT 1.
func (d *Datasource) checkManifestHealth(ctx context.Context, m *manifest.Manifest) (*backend.CheckHealthResult, error) {
	if m.Kind == manifest.KindSQL {
		return d.sqlHealth(ctx, m)
	}
	if err := checkRuntime(m); err != nil {
		return d.unhealthy(err)
	}
	if m.Health == nil {
		return &backend.CheckHealthResult{
			Status:  backend.HealthStatusOk,
			Message: fmt.Sprintf("Manifest %s loaded with %d queries (no health request declared).", m.Name, len(m.Queries)),
		}, nil
	}
	now := d.clock()
	req, err := buildRequest(ctx, m, m.Health, vars{params: map[string]any{}, settings: d.settings, from: now.Add(-time.Hour), to: now})
	if err != nil {
		return d.unhealthy(err)
	}
	if _, err := doJSON(d.client, req, d.responseLimit, hideBody); err != nil {
		return d.unhealthy(err)
	}
	return &backend.CheckHealthResult{Status: backend.HealthStatusOk, Message: fmt.Sprintf("Connected to %s using manifest %s", req.URL.Host, m.Name)}, nil
}

// unhealthy reports a failed health check with its source (REL-FR-01).
// Grafana expects health failures in the result, not as an error; the message
// quotes no upstream text (SEC-INSP-10) and is redacted because it can quote
// the connection's settings.
func (d *Datasource) unhealthy(err error) (*backend.CheckHealthResult, error) {
	return &backend.CheckHealthResult{
		Status:      backend.HealthStatusError,
		Message:     d.redact(err.Error()),
		ErrorSource: sourceOf(err),
	}, nil
}

// CallResource serves the datasource's resources; a panic answers 500 with a
// generic message (REL-NFR-01).
func (d *Datasource) CallResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) (err error) {
	defer func() {
		if r := recover(); r != nil {
			d.logPanic(ctx, "CallResource", r, "path", req.Path)
			err = sender.Send(panicResourceResponse())
		}
	}()
	return d.callResource(ctx, req, sender)
}

// callResource routes a resource call.
func (d *Datasource) callResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	switch req.Path {
	case "manifest":
		return d.manifestResource(ctx, req, sender)
	case "inspect":
		return d.inspectResource(ctx, req, sender)
	default:
		return sender.Send(&backend.CallResourceResponse{Status: http.StatusNotFound, ErrorSource: backend.ErrorSourceDownstream})
	}
}

// manifestResource serves GET /manifest: the resolved manifest for the query
// editor, so the browser reads the same version the backend runs. With
// ?draft=true it serves the unpublished draft, to registry editors only
// (SEC-FR-09).
func (d *Datasource) manifestResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	draft := wantsDraft(req.URL)
	if draft && !resourceAccess(req).drafts() {
		return sender.Send(draftRefusedResource())
	}
	r, err := d.manifest(ctx, draft)
	if err != nil {
		src := sourceOf(err)
		body, _ := json.Marshal(map[string]string{"message": err.Error()})
		return sender.Send(&backend.CallResourceResponse{Status: resourceStatus(src), Body: body, ErrorSource: src})
	}
	body, err := json.Marshal(r.Manifest)
	if err != nil {
		return err
	}
	return sender.Send(&backend.CallResourceResponse{
		Status:  http.StatusOK,
		Headers: map[string][]string{"Content-Type": {"application/json"}},
		Body:    body,
	})
}

// upstreamFailure answers a query whose upstream request failed. A timeout
// gets a gateway-timeout status, whichever timer fired first: the HTTP
// client's or the request context's (HTTP-NFR-01).
func (d *Datasource) upstreamFailure(err error, run queryRun) backend.DataResponse {
	status := backend.StatusBadGateway
	if isTimeout(err) {
		status = backend.StatusTimeout
	}
	return backend.ErrDataResponseWithSource(status, backend.ErrorSourceDownstream, d.redact(run.upstreamMessage(err)))
}

func isTimeout(err error) bool {
	var netErr net.Error
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout())
}
