package plugin

import (
	"fmt"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
)

// metricsNamespace prefixes every metric this plugin exports (OBS-FR-02).
const metricsNamespace = "entire"

// unknownLabel stands in for a manifest or query that could not be
// identified, so a label never carries a value a client typed (OBS-NFR-01).
const unknownLabel = "unknown"

// Metrics are the plugin process's Prometheus collectors. They are registered
// on the default registry, which the SDK serves to Grafana at
// /api/plugins/yesoreyeram-entire-datasource/metrics.
var Metrics = newRuntimeMetrics(prometheus.DefaultRegisterer)

// queryObserver records the outcome of one query.
type queryObserver interface {
	observeQuery(rec *queryRecord, res backend.DataResponse, elapsed time.Duration)
}

// connectionObserver is what a connection records: its queries, its host
// policy refusals, the requests to inspect a response and the previews that
// hide part of one.
type connectionObserver interface {
	queryObserver
	refusalObserver
	inspectObserver
	previewObserver
}

// cacheObserver records how the registry answered a resolve.
type cacheObserver interface {
	cacheHit()
	cacheMiss()
	cacheError()
}

// runtimeMetrics implements queryObserver and cacheObserver with Prometheus
// collectors. Labels are limited to the manifest name, the query id, the
// status class and the error source (refusals: the rule and the connector): never URLs, parameter values or connection identifiers, so
// series stay bounded by what is published in the registry (OBS-NFR-01).
type runtimeMetrics struct {
	requests      *prometheus.CounterVec
	duration      *prometheus.HistogramVec
	responseBytes *prometheus.HistogramVec
	cacheHits     prometheus.Counter
	cacheMisses   prometheus.Counter
	cacheErrors   prometheus.Counter
	refusals      *prometheus.CounterVec
	inspects      *prometheus.CounterVec
	previews      *prometheus.CounterVec
}

// newRuntimeMetrics creates the collectors and registers them on reg.
func newRuntimeMetrics(reg prometheus.Registerer) *runtimeMetrics {
	m := &runtimeMetrics{
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "requests_total",
			Help:      "Queries run by Entire connections, by manifest, query, status class and error source (none, downstream or plugin).",
		}, []string{"manifest", "query", "status_class", "error_source"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: metricsNamespace,
			Name:      "request_duration_seconds",
			Help:      "Time to run a query, upstream call included, by manifest and query.",
			Buckets:   []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30},
		}, []string{"manifest", "query"}),
		responseBytes: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: metricsNamespace,
			Name:      "response_bytes",
			Help:      "Size of upstream HTTP response bodies, by manifest and query.",
			Buckets:   prometheus.ExponentialBuckets(256, 4, 9), // 256 B to 16 MiB
		}, []string{"manifest", "query"}),
		cacheHits: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "registry_cache_hits_total",
			Help:      "Published manifests served from the registry cache without reading the registry.",
		}),
		cacheMisses: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "registry_cache_misses_total",
			Help:      "Published manifest resolves that needed a registry read.",
		}),
		cacheErrors: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "registry_cache_errors_total",
			Help:      "Registry cache misses that failed to resolve a manifest.",
		}),
		refusals: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "host_policy_refusals_total",
			Help:      "Requests and database dials the host policy refused, by rule and connector (http or sql).",
		}, []string{"rule", "connector"}),
		inspects: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "inspect_total",
			Help:      "HTTP queries that asked for upstream response details, by outcome (shown, refused or unavailable from the inspect route; withheld or alert from queries).",
		}, []string{"outcome"}),
		previews: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "preview_masked_total",
			Help:      "Body previews of the inspect route that hide part of an upstream body, by site (inspect or error) and kind (key: credential-like names; invalid_json or limit: the preview stops early).",
		}, []string{"site", "kind"}),
	}
	reg.MustRegister(m.requests, m.duration, m.responseBytes, m.cacheHits, m.cacheMisses, m.cacheErrors, m.refusals, m.inspects, m.previews)
	return m
}

// observeQuery counts a query and its duration and, for HTTP queries that
// got an answer, the response size. Draft runs from the manifest editor's
// Test tab are not counted: they are authoring traffic, and their manifest
// and query ids are not yet published, so they would add unbounded series.
func (m *runtimeMetrics) observeQuery(rec *queryRecord, res backend.DataResponse, elapsed time.Duration) {
	if rec.draft {
		return
	}
	manifest, query := rec.labels()
	m.requests.WithLabelValues(manifest, query, statusClass(statusOf(res)), errorSourceLabel(res)).Inc()
	m.duration.WithLabelValues(manifest, query).Observe(elapsed.Seconds())
	if rec.upstream != nil && rec.upstream.Status != 0 {
		m.responseBytes.WithLabelValues(manifest, query).Observe(float64(rec.upstream.Bytes))
	}
}

// hostRefused counts a host policy refusal (SEC-FR-08). The host is not a
// label: rule and connector are fixed sets, so series stay bounded; the log
// line names the host.
func (m *runtimeMetrics) hostRefused(rule netguard.Rule, connector string) {
	m.refusals.WithLabelValues(string(rule), connector).Inc()
}

// observeInspect counts a request to inspect a response (SEC-INSP-08). Draft
// runs count too: the outcome is the only label, so they add no series.
func (m *runtimeMetrics) observeInspect(outcome inspectOutcome) {
	m.inspects.WithLabelValues(string(outcome)).Inc()
}

// observePreviewMasked counts a body preview that hides part of the body
// (SEC-INSP-08); both labels are fixed sets.
func (m *runtimeMetrics) observePreviewMasked(site previewSite, change previewChange) {
	m.previews.WithLabelValues(string(site), string(change)).Inc()
}

func (m *runtimeMetrics) cacheHit()   { m.cacheHits.Inc() }
func (m *runtimeMetrics) cacheMiss()  { m.cacheMisses.Inc() }
func (m *runtimeMetrics) cacheError() { m.cacheErrors.Inc() }

// labels returns the manifest and query labels of a query. The query id is
// the client's input until the manifest is found to declare it, so it is
// only used once known; the manifest name comes from the registry.
func (rec *queryRecord) labels() (manifest, query string) {
	manifest, query = unknownLabel, unknownLabel
	if rec.manifest != "" {
		manifest = rec.manifest
	}
	if rec.knownQuery {
		query = rec.queryID
	}
	return manifest, query
}

// statusClass groups an HTTP-style status into 2xx, 3xx, 4xx or 5xx;
// anything else is "unknown".
func statusClass(status int) string {
	if status < 100 || status > 599 {
		return unknownLabel
	}
	return fmt.Sprintf("%dxx", status/100)
}

// errorSourceLabel is "none" for a query that succeeded, else the source of
// its error (REL-FR-01): "downstream" or "plugin". The datasource classifies
// every failure; one that slipped through counts as "plugin", as Grafana's
// error-source middleware would count it.
func errorSourceLabel(res backend.DataResponse) string {
	switch {
	case res.Error == nil:
		return "none"
	case res.ErrorSource == backend.ErrorSourceDownstream:
		return string(backend.ErrorSourceDownstream)
	default:
		return string(backend.ErrorSourcePlugin)
	}
}

// nopMetrics discards everything; it stands in when no collectors are set.
type nopMetrics struct{}

func (nopMetrics) observeQuery(*queryRecord, backend.DataResponse, time.Duration) {}
func (nopMetrics) hostRefused(netguard.Rule, string)                              {}
func (nopMetrics) observeInspect(inspectOutcome)                                  {}
func (nopMetrics) observePreviewMasked(previewSite, previewChange)                {}
func (nopMetrics) cacheHit()                                                      {}
func (nopMetrics) cacheMiss()                                                     {}
func (nopMetrics) cacheError()                                                    {}
