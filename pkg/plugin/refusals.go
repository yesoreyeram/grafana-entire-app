package plugin

import (
	"context"
	"net"
	"net/http"

	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
)

// Connector labels for host policy refusals: which kind of call was refused.
const (
	connectorHTTP = "http"
	connectorSQL  = "sql"
)

// refusalObserver counts host policy refusals (SEC-FR-08).
type refusalObserver interface {
	hostRefused(rule netguard.Rule, connector string)
}

// reportRefusal logs and counts err when it is a host policy refusal
// (SEC-FR-08), so admins can see which connections try to reach hosts the
// policy forbids. The line names the host as the request gave it and the
// rule, never the resolved address; the host is redacted like every other
// connection-scoped value, in case a template put a secret into it.
func (d *Datasource) reportRefusal(ctx context.Context, connector string, err error) {
	refusal, ok := netguard.AsBlocked(err)
	if !ok {
		return
	}
	d.log(ctx).Warn("Host policy refused a request",
		"datasourceUid", d.uid,
		"connector", connector,
		"host", d.redact(refusal.Host),
		"rule", string(refusal.Rule))
	d.observer().hostRefused(refusal.Rule, connector)
}

// reportingTransport reports the refusals of an HTTP connection's outermost
// transport: the hostname and scheme checks of every hop, and the address
// check of its dialer, whose refusal the transport passes up. Wrapping only
// the outermost layer reports each refused hop once.
func (d *Datasource) reportingTransport(next http.RoundTripper) http.RoundTripper {
	return roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		res, err := next.RoundTrip(req)
		d.reportRefusal(req.Context(), connectorHTTP, err)
		return res, err
	})
}

// reportingDial reports the refusals of a database dialer. Drivers may dial
// again after a refusal; each refused dial is reported.
func (d *Datasource) reportingDial(connector string, dial netguard.DialFunc) netguard.DialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		d.reportRefusal(ctx, connector, err)
		return conn, err
	}
}

// roundTripperFunc adapts a function to http.RoundTripper.
type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
