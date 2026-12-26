package plugin

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
)

// loopbackHTTP lets tests reach plain-http httptest servers on loopback,
// which the default host policy refuses (SEC-FR-01, SEC-FR-02).
var loopbackHTTP = netguard.Config{AllowedInternalNetworks: "127.0.0.0/8, ::1", AllowHTTP: true}

func testPolicy(t *testing.T, c netguard.Config) *netguard.Policy {
	t.Helper()
	p, err := netguard.Parse(c)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// testDeps are a connection's dependencies in tests (TST-NFR-02): the
// loopback policy, no metrics, and the process connection set, which
// withConnections swaps for tests of Shutdown.
func testDeps(t *testing.T) deps {
	t.Helper()
	return deps{
		policy:   testPolicy(t, loopbackHTTP),
		resolver: net.DefaultResolver,
		logger:   backend.Logger,
		tracker:  connections,
		now:      time.Now,
	}
}

// withPolicy returns d with the host policy c.
func (d deps) withPolicy(t *testing.T, c netguard.Config) deps {
	t.Helper()
	d.policy = testPolicy(t, c)
	return d
}

// newTestDatasource creates a connection with d from the instance URL, JSON
// settings and secrets.
func newTestDatasource(t *testing.T, d deps, url string, jsonData map[string]any, secure map[string]string) *Datasource {
	t.Helper()
	b, err := json.Marshal(jsonData)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := newDatasourceFactory(d)(context.Background(), backend.DataSourceInstanceSettings{URL: url, JSONData: b, DecryptedSecureJSONData: secure})
	if err != nil {
		t.Fatal(err)
	}
	return inst.(*Datasource)
}
