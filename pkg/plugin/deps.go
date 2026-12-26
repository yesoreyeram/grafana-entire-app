package plugin

import (
	"context"
	"net"
	"net/http"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/instancemgmt"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
)

// deps are what a connection takes from its plugin process (TST-NFR-02):
// where manifests come from, the host policy and DNS resolver its requests
// and database dials are checked with, its logger, metrics and clock, and the
// set that closes it on shutdown. Production uses processDeps; tests inject
// their own so they need no network and no package state.
type deps struct {
	source   ManifestSource
	policy   *netguard.Policy
	resolver netguard.Resolver
	logger   runtimeLogger
	metrics  connectionObserver // nil means no metrics
	inspect  inspectGate
	tracker  *connectionSet
	now      func() time.Time
}

// processDeps are the plugin process's defaults. They are read when a
// connection is created, so a connection uses the policy in force then.
func processDeps() deps {
	return deps{
		source:   Registry,
		policy:   HostPolicy,
		resolver: net.DefaultResolver,
		logger:   backend.Logger,
		metrics:  Metrics,
		inspect:  processInspectGate(),
		tracker:  connections,
		now:      time.Now,
	}
}

// NewDatasource creates one connection with the process defaults: its own
// settings plus the name of a manifest in the app's registry. The manifest
// itself is not stored here; the published definition is resolved from the
// registry when needed.
//
// Invalid settings don't fail instance creation: the error is kept and
// reported by Save & test and by every query, where users can see it.
func NewDatasource(ctx context.Context, s backend.DataSourceInstanceSettings) (instancemgmt.Instance, error) {
	return newDatasourceFactory(processDeps())(ctx, s)
}

// newDatasourceFactory returns an instance factory whose connections use d.
func newDatasourceFactory(d deps) func(context.Context, backend.DataSourceInstanceSettings) (instancemgmt.Instance, error) {
	return func(ctx context.Context, s backend.DataSourceInstanceSettings) (instancemgmt.Instance, error) {
		ds := &Datasource{
			uid:      s.UID,
			source:   d.source,
			policy:   d.policy,
			resolver: d.resolver,
			client:   &http.Client{},
			logger:   d.logger,
			metrics:  d.metrics,
			inspect:  d.inspect,
			tracker:  d.tracker,
			now:      d.now,
		}
		ds.err = ds.configure(ctx, s)
		if ds.tracker != nil {
			ds.tracker.add(ds)
		}
		ds.logConfigured(ctx)
		return ds, nil
	}
}
