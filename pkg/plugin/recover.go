package plugin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"runtime/debug"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// internalErrorMessage is all a user sees of a panic: the panic value and stack
// can hold request data, so they go to the server log only (REL-NFR-01).
const internalErrorMessage = "internal error in the Entire datasource; the Grafana server log has the details"

// errorLogger is the part of the SDK logger the panic handlers need, so tests
// can record what is logged.
type errorLogger interface {
	Error(msg string, args ...any)
}

// logPanic writes one error line for a recovered panic: where it happened,
// the connection, the panic value with the connection's secrets redacted, and
// the stack. Stack frames hold code locations, not argument values.
func (d *Datasource) logPanic(where string, recovered any, args ...any) {
	fields := append([]any{
		"handler", where,
		"datasourceUid", d.uid,
		"panic", d.redact(fmt.Sprint(recovered)),
		"stack", string(debug.Stack()),
	}, args...)
	d.logger.Error("Recovered from panic", fields...)
}

// panicResponse is the error a query gets when it panicked: a plugin error,
// not a downstream one, because the bug is in this runtime.
func panicResponse() backend.DataResponse {
	return backend.ErrDataResponseWithSource(backend.StatusInternal, backend.ErrorSourcePlugin, internalErrorMessage)
}

// panicHealthResult reports a panic in Save & test as a failed check.
func panicHealthResult() *backend.CheckHealthResult {
	return &backend.CheckHealthResult{Status: backend.HealthStatusError, Message: internalErrorMessage}
}

// panicResourceResponse answers a resource call that panicked.
func panicResourceResponse() *backend.CallResourceResponse {
	body, _ := json.Marshal(map[string]string{"message": internalErrorMessage})
	return &backend.CallResourceResponse{
		Status:  http.StatusInternalServerError,
		Headers: map[string][]string{"Content-Type": {"application/json"}},
		Body:    body,
	}
}
