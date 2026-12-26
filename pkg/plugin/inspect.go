package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/gtime"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/access"
)

// Inspect details are what an upstream returned before the frame mapping: its
// response headers and the start of its body (RFC 0014). They can hold fields
// the manifest deliberately leaves out, so only registry editors see them, and
// only through the POST inspect resource route. QueryData never returns them,
// for anyone: Grafana can cache its answers and replay them to other users.

// resourceCacheVerified is gate C1 of RFC 0014 (SEC-INSP-11): evidence, on the
// oldest and newest supported Grafana with Enterprise caching on, that POST
// resource calls are never answered from a Grafana cache. The route answers
// 503 until that evidence is recorded in the RFC and this is set to true.
const resourceCacheVerified = false

// inspectOutcome is what became of a request to inspect a response, as the
// metric and the query log report it (SEC-INSP-08).
type inspectOutcome string

const (
	inspectShown       inspectOutcome = "shown"       // the route ran the query for an inspector
	inspectRefused     inspectOutcome = "refused"     // the route's caller may not inspect
	inspectUnavailable inspectOutcome = "unavailable" // access couldn't be checked, or gate C1 is closed
	inspectWithheld    inspectOutcome = "withheld"    // a query asked; it ran without the details
	inspectAlert       inspectOutcome = "alert"       // an alert or recording rule's query asked
)

const (
	// inspectWithheldNotice tells a query's caller where the details are.
	inspectWithheldNotice = "Response headers and body are only shown in the manifest Test tab, to users who can edit manifests."
	// inspectRefusedMessage and inspectUnavailableMessage are the route's own refusals.
	inspectRefusedMessage     = "Only users who can edit manifests can see what the upstream returned."
	inspectUnavailableMessage = "Response details are not available right now. Run the query without them."
)

// Defaults Grafana's query API applies to a query that doesn't set them.
const (
	defaultQueryInterval = time.Second
	defaultMaxDataPoints = 100
	// maxQueryIntervalMs keeps a client's interval well inside time.Duration.
	maxQueryIntervalMs = float64(366 * 24 * time.Hour / time.Millisecond)
)

// inspectObserver counts requests to inspect a response.
type inspectObserver interface {
	observeInspect(outcome inspectOutcome)
}

// inspectGate decides whether the inspect route shows details. Its zero value
// shows them to nobody.
type inspectGate struct {
	// allowed reports whether a caller may inspect; an error means it couldn't
	// be checked, which never shows details.
	allowed func(user *backend.User, fromAlert bool) (bool, error)
	// cacheVerified is gate C1: see resourceCacheVerified.
	cacheVerified bool
}

// errNoInspectCheck closes a gate that was wired without an access check.
var errNoInspectCheck = errors.New("no inspect access check is configured")

// processInspectGate is the gate connections use in production.
func processInspectGate() inspectGate {
	return inspectGate{
		allowed:       func(user *backend.User, fromAlert bool) (bool, error) { return access.CanInspect(user, fromAlert), nil },
		cacheVerified: resourceCacheVerified,
	}
}

// decide returns inspectShown when the caller gets the details. The access
// check comes first, so a caller who may not inspect always learns that and
// never the state of the gate. The error says why access couldn't be checked.
func (g inspectGate) decide(caller requestAccess) (inspectOutcome, error) {
	if g.allowed == nil {
		return inspectUnavailable, errNoInspectCheck
	}
	ok, err := g.allowed(caller.user, caller.fromAlert)
	switch {
	case err != nil:
		return inspectUnavailable, err
	case !ok:
		return inspectRefused, nil
	case !g.cacheVerified:
		return inspectUnavailable, nil
	default:
		return inspectShown, nil
	}
}

// queryRun is how a query runs: for whom and, on the inspect route only, where
// the details of its HTTP exchange go.
type queryRun struct {
	access     requestAccess
	inspection *inspection
}

// inspectOutcome is what an HTTP query's log line and metric report; asked is
// the query's own inspect flag, which only matters outside the inspect route.
func (r queryRun) inspectOutcome(asked bool) inspectOutcome {
	switch {
	case r.inspection != nil:
		return inspectShown
	case !asked:
		return ""
	case r.access.fromAlert:
		return inspectAlert
	default:
		return inspectWithheld
	}
}

// upstreamMessage words a failed upstream request: with what the upstream sent
// on the inspect route only, without any of its text for every other query
// (SEC-INSP-10).
func (r queryRun) upstreamMessage(err error) string {
	if r.inspection != nil {
		return upstreamDetail(err, r.inspection.bodies.redact)
	}
	return err.Error()
}

// quoteBody is how the error of a failed upstream request quotes the body: on
// the inspect route only (SEC-INSP-06).
func (r queryRun) quoteBody() bodyQuoter {
	if r.inspection != nil {
		return r.inspection.bodies.errorSnippet
	}
	return hideBody
}

// inspection receives the details of one HTTP exchange. They stay out of the
// frame, so no code path that returns or stores a frame can leak them.
type inspection struct {
	bodies   bodyPreviewer
	request  *requestSummary
	response *responseSummary
}

// record keeps the exchange with its response details. It does nothing for a
// nil inspection, which is what every query outside the inspect route has.
func (i *inspection) record(ex exchange, res upstreamResponse, creds credentials) {
	if i == nil {
		return
	}
	i.request = &ex.request
	if res.status == 0 {
		return
	}
	ex.response.inspect(res, creds, i.bodies)
	i.response = &ex.response
}

// noteInspectWithheld marks the frames of a query that asked for the details
// and tells its caller where they are shown (SEC-INSP-03).
func noteInspectWithheld(frames data.Frames) {
	for _, frame := range frames {
		if frame.Meta == nil {
			continue
		}
		if custom, ok := frame.Meta.Custom.(map[string]any); ok {
			custom["inspect"] = string(inspectWithheld)
		}
		frame.AppendNotices(data.Notice{Severity: data.NoticeSeverityInfo, Text: inspectWithheldNotice})
	}
}

// inspectRequest is the body of POST inspect: one query object of the
// /api/ds/query API and its time range, in the same formats.
type inspectRequest struct {
	Query json.RawMessage `json:"query"`
	From  string          `json:"from"`
	To    string          `json:"to"`
}

// inspectResponse answers POST inspect with HTTP 200 whatever became of the
// query; the route's own refusals are the only other statuses.
type inspectResponse struct {
	Frame       *data.Frame      `json:"frame,omitempty"`
	Error       string           `json:"error,omitempty"`
	Status      int              `json:"status,omitempty"`
	ErrorSource string           `json:"errorSource,omitempty"`
	Request     *requestSummary  `json:"request,omitempty"`  // absent when the query failed before a request was built
	Response    *responseSummary `json:"response,omitempty"` // absent when no upstream answer arrived
}

// inspectResource serves POST /inspect: it runs one query and returns its
// frame with the details of the HTTP exchange, to registry editors only
// (SEC-INSP-01). Nothing is parsed or sent upstream for a refused caller.
func (d *Datasource) inspectResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	if req.Method != http.MethodPost {
		return sendInspectError(sender, http.StatusMethodNotAllowed, backend.ErrorSourceDownstream, "method_not_allowed", "Use POST.")
	}
	caller := resourceAccess(req)
	switch outcome, err := d.inspect.decide(caller); outcome {
	case inspectShown:
	case inspectRefused:
		d.log(ctx).Warn("Inspect request refused", "datasourceUid", d.uid, "inspect", string(outcome))
		d.observer().observeInspect(outcome)
		return sendInspectError(sender, http.StatusForbidden, backend.ErrorSourceDownstream, "inspect_refused", inspectRefusedMessage)
	default:
		src := backend.ErrorSourceDownstream // the closed gate is a deliberate answer, not a fault
		if err != nil {
			src = backend.ErrorSourcePlugin
			d.log(ctx).Error("Inspect access could not be checked", "datasourceUid", d.uid, "inspect", string(outcome), "error", d.redact(err.Error()))
		}
		d.observer().observeInspect(outcome)
		return sendInspectError(sender, http.StatusServiceUnavailable, src, "inspect_unavailable", inspectUnavailableMessage)
	}
	q, err := d.inspectQuery(req.Body)
	if err != nil {
		return sendInspectError(sender, http.StatusBadRequest, backend.ErrorSourceDownstream, "bad_request", err.Error())
	}
	details := &inspection{bodies: d.bodyPreviewer()}
	res := d.safeQuery(ctx, q, queryRun{access: caller, inspection: details})
	return sendInspect(sender, http.StatusOK, "", newInspectResponse(res, details))
}

// inspectQuery reads the query of a POST inspect body as Grafana's query API
// would hand it to QueryData.
func (d *Datasource) inspectQuery(body []byte) (backend.DataQuery, error) {
	var in inspectRequest
	if err := json.Unmarshal(body, &in); err != nil {
		return backend.DataQuery{}, fmt.Errorf("request body: %w", err)
	}
	if len(in.Query) == 0 {
		return backend.DataQuery{}, errors.New("request body: query is missing")
	}
	var common struct {
		RefID         string  `json:"refId"`
		IntervalMs    float64 `json:"intervalMs"`
		MaxDataPoints int64   `json:"maxDataPoints"`
	}
	if err := json.Unmarshal(in.Query, &common); err != nil {
		return backend.DataQuery{}, fmt.Errorf("query: %w", err)
	}
	timeRange, err := parseTimeRange(in.From, in.To, d.clock())
	if err != nil {
		return backend.DataQuery{}, err
	}
	q := backend.DataQuery{
		RefID:         common.RefID,
		JSON:          in.Query,
		TimeRange:     timeRange,
		Interval:      defaultQueryInterval,
		MaxDataPoints: defaultMaxDataPoints,
	}
	if common.IntervalMs > 0 {
		q.Interval = time.Duration(min(common.IntervalMs, maxQueryIntervalMs) * float64(time.Millisecond))
	}
	if common.MaxDataPoints > 0 {
		q.MaxDataPoints = common.MaxDataPoints
	}
	return q, nil
}

// parseTimeRange reads a time range as /api/ds/query takes it: relative to now
// (now-6h) or epoch milliseconds.
func parseTimeRange(from, to string, now time.Time) (backend.TimeRange, error) {
	r := gtime.TimeRange{From: from, To: to, Now: now}
	start, err := r.ParseFrom()
	if err != nil {
		return backend.TimeRange{}, fmt.Errorf("from: %w", err)
	}
	end, err := r.ParseTo()
	if err != nil {
		return backend.TimeRange{}, fmt.Errorf("to: %w", err)
	}
	return backend.TimeRange{From: start, To: end}, nil
}

// newInspectResponse describes the outcome of an inspected query.
func newInspectResponse(res backend.DataResponse, details *inspection) inspectResponse {
	out := inspectResponse{
		Status:      statusOf(res),
		ErrorSource: string(res.ErrorSource),
		Request:     details.request,
		Response:    details.response,
	}
	if len(res.Frames) > 0 {
		out.Frame = res.Frames[0]
	}
	if res.Error != nil {
		out.Error = res.Error.Error()
	}
	return out
}

// sendInspectError answers one of the route's own refusals.
func sendInspectError(sender backend.CallResourceResponseSender, status int, src backend.ErrorSource, code, message string) error {
	return sendInspect(sender, status, src, map[string]string{"code": code, "message": message})
}

// sendInspect answers the inspect route. Neither a browser nor a proxy may
// store the answer (SEC-INSP-02).
func sendInspect(sender backend.CallResourceResponseSender, status int, src backend.ErrorSource, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode the inspect response: %w", err)
	}
	return sender.Send(&backend.CallResourceResponse{
		Status: status,
		Headers: map[string][]string{
			"Content-Type":  {"application/json"},
			"Cache-Control": {"no-store, private"},
		},
		Body:        body,
		ErrorSource: src,
	})
}
