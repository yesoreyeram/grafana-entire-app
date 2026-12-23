package plugin

import (
	"fmt"

	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// queryParams returns the values a query's templates see (SEC-FR-11): each
// declared param's value from the request, or its default. A request can only
// set the params its query declares. A key reserved for connection fields
// (config.*) or built-ins (__*) is refused, so a Viewer can't override a
// connection value or the time range. Other undeclared keys are ignored: a
// saved panel keeps working after its param is removed from the manifest, and
// the value never reaches a template.
func queryParams(qt *manifest.QueryType, given map[string]any) (map[string]any, error) {
	for key := range given {
		if manifest.ReservedParamKey(key) {
			return nil, fmt.Errorf("query %q: param %q is reserved: params can't start with \"config.\" or \"__\"", qt.ID, key)
		}
	}
	params := make(map[string]any, len(qt.Params))
	for i := range qt.Params {
		p := &qt.Params[i]
		if v, ok := given[p.Key]; ok {
			params[p.Key] = v
		} else if p.Default != nil {
			params[p.Key] = p.Default
		}
	}
	return params, nil
}
