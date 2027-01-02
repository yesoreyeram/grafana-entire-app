package plugin

import (
	"context"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
)

// runtimeLogger is the part of the SDK logger the connection uses, so tests
// can record what is logged.
type runtimeLogger interface {
	Debug(msg string, args ...any)
	Info(msg string, args ...any)
	Warn(msg string, args ...any)
	Error(msg string, args ...any)
}

// contextLogger is implemented by the SDK logger: the returned logger adds
// the request's trace and user context to every line.
type contextLogger interface {
	FromContext(ctx context.Context) log.Logger
}

// nopLogger discards everything; it stands in when a connection has no logger.
type nopLogger struct{}

func (nopLogger) Debug(string, ...any) {}
func (nopLogger) Info(string, ...any)  {}
func (nopLogger) Warn(string, ...any)  {}
func (nopLogger) Error(string, ...any) {}

// log returns the connection's logger, bound to the request context when the
// logger supports it.
func (d *Datasource) log(ctx context.Context) runtimeLogger {
	switch l := d.logger.(type) {
	case nil:
		return nopLogger{}
	case contextLogger:
		return l.FromContext(ctx)
	default:
		return l
	}
}

// observer returns the connection's metrics, or a no-op when it has none.
func (d *Datasource) observer() connectionObserver {
	if d.metrics == nil {
		return nopMetrics{}
	}
	return d.metrics
}

// clock is the time queries are measured with.
func (d *Datasource) clock() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

// queryRecord is what one query's log line reports (OBS-FR-01). The query
// fills it in as it learns each part, so a query that fails early still logs
// what was known. It holds identifiers and sizes only: never parameter values,
// URLs, bodies or error text that could quote a response.
type queryRecord struct {
	refID      string
	queryID    string
	knownQuery bool // the manifest declares queryID, so it may label metrics
	manifest   string
	revision   int
	kind       string
	draft      bool
	inspect    inspectOutcome   // empty when the query didn't ask to inspect
	upstream   *responseSummary // the HTTP exchange, when a request was sent
}

// logQuery writes one structured line per query at the level its outcome
// calls for (OBS-NFR-02): debug when it succeeded or its caller cancelled it
// (REL-FR-05), error when the runtime itself failed (a plugin error), warn
// for every other failure: the upstream, the user's input or the
// connection's settings.
func (d *Datasource) logQuery(ctx context.Context, rec *queryRecord, res backend.DataResponse, elapsed time.Duration) {
	fields := rec.fields(d.uid, res, elapsed)
	logger := d.log(ctx)
	switch {
	case res.Error == nil:
		logger.Debug("Query succeeded", fields...)
	case isCancelled(res):
		// The caller went away (REL-FR-05): nothing to act on.
		logger.Debug("Query cancelled", fields...)
	case res.ErrorSource == backend.ErrorSourcePlugin:
		// Plugin errors carry the runtime's own messages, not upstream text.
		logger.Error("Query failed", append(fields, "error", d.redact(res.Error.Error()))...)
	default:
		logger.Warn("Query failed", fields...)
	}
}

// fields lists the record as key-value pairs for the SDK logger.
func (rec *queryRecord) fields(uid string, res backend.DataResponse, elapsed time.Duration) []any {
	fields := []any{
		"datasourceUid", uid,
		"refId", rec.refID,
		"manifest", rec.manifest,
		"revision", rec.revision,
		"queryId", rec.queryID,
		"kind", rec.kind,
		"draft", rec.draft,
		"status", statusOf(res),
		"durationMs", durationMs(elapsed),
	}
	if res.ErrorSource != "" {
		fields = append(fields, "errorSource", string(res.ErrorSource))
	}
	if rec.inspect != "" {
		fields = append(fields, "inspect", string(rec.inspect))
	}
	if rec.upstream != nil {
		fields = append(fields,
			"upstreamStatus", rec.upstream.Status,
			"upstreamBytes", rec.upstream.Bytes,
			"upstreamMs", rec.upstream.DurationMs)
	}
	return fields
}

// statusOf is the response's status as Grafana reports it: 200 for a result
// without an explicit status.
func statusOf(res backend.DataResponse) int {
	if res.Status == 0 && res.Error == nil {
		return int(backend.StatusOK)
	}
	return int(res.Status)
}

// logConfigured records a connection's creation (lifecycle, info) or, when
// its settings are invalid, a warning; the settings error is redacted because
// it can quote a setting's value. A secret too short to redact gets a warning
// of its own (AUTH-NFR-06), so operators learn why messages lack details.
func (d *Datasource) logConfigured(ctx context.Context) {
	logger := d.log(ctx)
	if d.err != nil {
		logger.Warn("Connection settings are invalid", "datasourceUid", d.uid, "error", d.redact(d.err.Error()))
		return
	}
	logger.Info("Connection configured", "datasourceUid", d.uid, "manifest", d.settings.Manifest)
	if d.hasShortSecret() {
		logger.Warn("Connection has a secret shorter than 3 characters; error details are withheld", "datasourceUid", d.uid)
	}
}
