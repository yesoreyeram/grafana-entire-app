package plugin

import (
	"context"
	"errors"
	"net/http"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// Every failure the datasource answers names its source (REL-FR-01), so
// Grafana's plugin SLOs, the query log level (OBS-NFR-02) and
// entire_requests_total count Entire's own faults apart from the ones the
// user or the upstream caused:
//
//   - plugin: the runtime itself failed: the manifest registry couldn't be
//     read, the connection was closed under the query, or a panic.
//   - downstream: everything else: the upstream API or database, the query
//     the user sent, the manifest the user published, the connection's
//     settings, the host policy, and a request cancelled or timed out by
//     Grafana.

// sourceOf classifies err. Cancellation and deadlines are checked first: a
// registry read cut short by a dashboard refresh is not a registry fault.
func sourceOf(err error) backend.ErrorSource {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return backend.ErrorSourceDownstream
	case isReadFailure(err), errors.Is(err, errConnectionClosed), backend.IsPluginError(err):
		return backend.ErrorSourcePlugin
	default:
		return backend.ErrorSourceDownstream
	}
}

// userError answers a query that the user's input, the published manifest
// or the connection's settings made fail.
func userError(status backend.Status, msg string) backend.DataResponse {
	return backend.ErrDataResponseWithSource(status, backend.ErrorSourceDownstream, msg)
}

// classifiedError answers a query that failed with err, worded as msg: a
// plugin fault is unavailable (worth retrying), a timeout is a gateway
// timeout and anything else downstream is a bad request.
func classifiedError(err error, msg string) backend.DataResponse {
	src := sourceOf(err)
	return backend.ErrDataResponseWithSource(failureStatus(err, src), src, msg)
}

// failureStatus picks the status for an error of the given source.
func failureStatus(err error, src backend.ErrorSource) backend.Status {
	switch {
	case src == backend.ErrorSourcePlugin:
		return http.StatusServiceUnavailable
	case isTimeout(err):
		return backend.StatusTimeout
	default:
		return backend.StatusBadRequest
	}
}

// resourceStatus is the HTTP status of a failed resource call.
func resourceStatus(src backend.ErrorSource) int {
	if src == backend.ErrorSourcePlugin {
		return http.StatusServiceUnavailable
	}
	return http.StatusBadRequest
}
