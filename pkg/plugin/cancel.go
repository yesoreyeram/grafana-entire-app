package plugin

import (
	"context"
	"errors"
	"fmt"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
)

// A dashboard refresh, a closed panel or a new Test tab run cancels the
// request context of the queries still running (REL-FR-05). The runtime then
// stops: queries not yet started send nothing upstream, and the one in flight
// is answered as cancelled, whatever error the HTTP client, the registry or
// the SQL driver reported when its call was cut short.

// statusClientClosedRequest is the status of a query whose caller went away
// before it finished: 499, as nginx and Grafana's data proxy report it.
const statusClientClosedRequest backend.Status = 499

// errQueryCancelled wraps context.Canceled, so Grafana's request metrics
// count the query as cancelled rather than failed.
var errQueryCancelled = fmt.Errorf("query cancelled by the caller: %w", context.Canceled)

// callerCancelled reports whether the caller cancelled ctx. A deadline is
// not a cancellation: it is answered as a timeout (HTTP-NFR-01).
func callerCancelled(ctx context.Context) bool {
	return errors.Is(ctx.Err(), context.Canceled)
}

// cancelledResponse answers a query whose caller cancelled it. It keeps the
// frames of the response it replaces, which describe the request that was
// sent, if any.
func cancelledResponse(frames data.Frames) backend.DataResponse {
	return backend.DataResponse{
		Frames:      frames,
		Error:       errQueryCancelled,
		Status:      statusClientClosedRequest,
		ErrorSource: backend.ErrorSourceDownstream,
	}
}

// isCancelled reports whether res answers a cancelled query.
func isCancelled(res backend.DataResponse) bool {
	return errors.Is(res.Error, context.Canceled)
}

// runCancellable runs one query unless its caller has already cancelled the
// request, and answers a failure caused by the cancellation as cancelled.
// A query that succeeded keeps its result even if the cancellation came
// right after it.
func (d *Datasource) runCancellable(ctx context.Context, q backend.DataQuery, rec *queryRecord, drafts draftAccess) backend.DataResponse {
	if callerCancelled(ctx) {
		return cancelledResponse(nil)
	}
	res := d.query(ctx, q, rec, drafts)
	if res.Error != nil && callerCancelled(ctx) {
		return cancelledResponse(res.Frames)
	}
	return res
}
