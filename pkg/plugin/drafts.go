package plugin

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/access"
)

// A manifest's draft has not been through the publish review (breaking-change
// confirmation, audit), so only registry editors may run or read it
// (SEC-FR-09). The client's draft flag is never trusted on its own: the
// decision comes from the request's user and origin, which Grafana sets.

// draftRefusedMessage tells the caller why their draft request was refused.
const draftRefusedMessage = "Only users who can change manifests can run or read unpublished drafts. Run the published manifest instead."

// draftAccess is whether one request may use unpublished drafts.
type draftAccess struct {
	allowed bool
}

// queryDraftAccess decides draft access for a query request.
func queryDraftAccess(req *backend.QueryDataRequest) draftAccess {
	return draftAccess{allowed: access.CanUseDrafts(req.PluginContext.User, hasHeader(req.Headers, backend.FromAlertHeaderName))}
}

// resourceDraftAccess decides draft access for a resource request.
func resourceDraftAccess(req *backend.CallResourceRequest) draftAccess {
	fromAlert := false
	for name, values := range req.Headers {
		if strings.EqualFold(name, backend.FromAlertHeaderName) && len(values) > 0 && values[0] != "" {
			fromAlert = true
		}
	}
	return draftAccess{allowed: access.CanUseDrafts(req.PluginContext.User, fromAlert)}
}

// hasHeader reports whether headers has a non-empty value for name, whatever
// the case of its key.
func hasHeader(headers map[string]string, name string) bool {
	for k, v := range headers {
		if strings.EqualFold(k, name) && v != "" {
			return true
		}
	}
	return false
}

// wantsDraft reports whether a manifest resource URL asks for the draft.
func wantsDraft(resourceURL string) bool {
	u, err := url.Parse(resourceURL)
	if err != nil {
		return false
	}
	return u.Query().Get("draft") == "true"
}

// draftRefused answers a query that asked for a draft without draft access.
// The caller chose to ask, so the error is downstream.
func draftRefused() backend.DataResponse {
	return userError(backend.StatusForbidden, draftRefusedMessage)
}

// draftRefusedResource answers a manifest resource request that asked for a
// draft without draft access.
func draftRefusedResource() *backend.CallResourceResponse {
	body, _ := json.Marshal(map[string]string{"message": draftRefusedMessage})
	return &backend.CallResourceResponse{
		Status:      http.StatusForbidden,
		Headers:     map[string][]string{"Content-Type": {"application/json"}},
		Body:        body,
		ErrorSource: backend.ErrorSourceDownstream,
	}
}
