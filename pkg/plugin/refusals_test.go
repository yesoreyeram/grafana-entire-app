package plugin

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
)

// SEC-FR-08: host policy refusals are logged with the connection UID, host
// and rule, never the resolved address, and counted by rule and connector.

const refusalMsg = "Host policy refused a request"

// refusalDS is a connection with the host policy c, a recording logger and
// fresh collectors.
func refusalDS(t *testing.T, c netguard.Config, url string) (*Datasource, *levelLogger, *runtimeMetrics) {
	t.Helper()
	ds := newDSWith(t, testDeps(t).withPolicy(t, c), url, map[string]any{}, nil)
	ds.uid = "conn-uid"
	logger := &levelLogger{}
	ds.logger = logger
	m, _ := newTestMetrics(t)
	ds.metrics = m
	return ds, logger, m
}

func TestHTTPRefusalsAreLoggedAndCountedOncePerHop(t *testing.T) {
	target := newRecorder(t)
	byName := strings.Replace(target.srv.URL, "127.0.0.1", "localhost", 1)
	loopback := "127.0.0.0/8"
	tests := []struct {
		name     string
		url      string
		policy   netguard.Config
		wantHost string
		wantRule netguard.Rule
	}{
		{"loopback upstream", target.srv.URL, netguard.Config{AllowHTTP: true}, "127.0.0.1", netguard.RuleInternalAddress},
		{"plain http", target.srv.URL, netguard.Config{AllowedInternalNetworks: loopback}, "127.0.0.1", netguard.RuleScheme},
		{"outside the allow-list", byName, netguard.Config{AllowedHosts: "api.example.com", AllowedInternalNetworks: loopback, AllowHTTP: true}, "localhost", netguard.RuleNotAllowed},
		{"redirect to a denied host", redirector(t, byName).URL, netguard.Config{DeniedHosts: "localhost", AllowedInternalNetworks: loopback, AllowHTTP: true}, "localhost", netguard.RuleDeniedHost},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ds, logger, m := refusalDS(t, tt.policy, tt.url)
			if res := run(t, ds, `{"queryId":"raw"}`); res.Error == nil {
				t.Fatalf("query succeeded, want a refusal")
			}
			line := logger.only(t, refusalMsg)
			want := map[string]any{"datasourceUid": "conn-uid", "connector": connectorHTTP, "host": tt.wantHost, "rule": string(tt.wantRule)}
			assertRefusalLine(t, line, want)
			if got := testutil.ToFloat64(m.refusals.WithLabelValues(string(tt.wantRule), connectorHTTP)); got != 1 {
				t.Errorf("refusals{%s,http} = %v, want 1", tt.wantRule, got)
			}
			if got := testutil.CollectAndCount(m.refusals); got != 1 {
				t.Errorf("refusal series = %d, want 1", got)
			}
		})
	}
	if target.hits.Load() != 0 {
		t.Errorf("upstream received %d requests, want none", target.hits.Load())
	}
}

func TestHealthCheckRefusalIsReported(t *testing.T) {
	target := newRecorder(t)
	ds, logger, m := refusalDS(t, netguard.Config{AllowHTTP: true}, target.srv.URL)
	ds.source = staticSource{mustManifest(t, `{"name":"demo","health":{"path":"/health"},"queries":[{"id":"raw","request":{"path":"/stats"}}]}`)}

	if _, err := ds.CheckHealth(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	assertRefusalLine(t, logger.only(t, refusalMsg), map[string]any{"connector": connectorHTTP, "rule": string(netguard.RuleInternalAddress)})
	if got := testutil.ToFloat64(m.refusals.WithLabelValues(string(netguard.RuleInternalAddress), connectorHTTP)); got != 1 {
		t.Errorf("refusals = %v, want 1", got)
	}
}

func TestAllowedRequestsReportNoRefusal(t *testing.T) {
	target := newRecorder(t)
	ds, logger, m := refusalDS(t, loopbackHTTP, target.srv.URL)
	if res := run(t, ds, `{"queryId":"raw"}`); res.Error != nil {
		t.Fatalf("query failed: %v", res.Error)
	}
	if strings.Contains(logger.text(), refusalMsg) {
		t.Errorf("allowed request logged a refusal: %s", logger.text())
	}
	if got := testutil.CollectAndCount(m.refusals); got != 0 {
		t.Errorf("refusal series = %d, want 0", got)
	}
}

func TestDatabaseDialRefusalIsReported(t *testing.T) {
	ds, logger, m := refusalDS(t, netguard.Config{}, "")
	_, err := ds.sqlOptions.Dial(context.Background(), "tcp", "127.0.0.1:5432")
	if !netguard.IsBlocked(err) {
		t.Fatalf("dial error = %v, want a refusal", err)
	}
	line := logger.only(t, refusalMsg)
	assertRefusalLine(t, line, map[string]any{"datasourceUid": "conn-uid", "connector": connectorSQL, "host": "127.0.0.1", "rule": string(netguard.RuleInternalAddress)})
	if got := testutil.ToFloat64(m.refusals.WithLabelValues(string(netguard.RuleInternalAddress), connectorSQL)); got != 1 {
		t.Errorf("refusals{internal_address,sql} = %v, want 1", got)
	}
}

func TestDialErrorsThatAreNotRefusalsAreNotReported(t *testing.T) {
	ds, logger, m := refusalDS(t, netguard.Config{}, "")
	failing := func(context.Context, string, string) (net.Conn, error) {
		return nil, fmt.Errorf("dial: %w", errors.New("connection refused"))
	}
	if _, err := ds.reportingDial(connectorSQL, failing)(context.Background(), "tcp", "db.example.com:5432"); err == nil {
		t.Fatal("dial succeeded, want its error passed on")
	}
	if strings.Contains(logger.text(), refusalMsg) || testutil.CollectAndCount(m.refusals) != 0 {
		t.Errorf("a plain dial error was reported as a refusal: %s", logger.text())
	}
}

// The log line never names the resolved address, and a secret a template put
// into the host is redacted (AUTH-NFR-01).
func TestRefusalLineHidesAddressesAndSecrets(t *testing.T) {
	ds, logger := loggedDS(t, "https://api.example.com")
	refusal := &netguard.BlockedError{Host: logSecret + ".example.com", Rule: netguard.RuleNotAllowed}
	ds.reportRefusal(context.Background(), connectorHTTP, fmt.Errorf("get: %w", refusal))

	logged := logger.text()
	if strings.Contains(logged, logSecret) {
		t.Errorf("refusal line leaks the secret: %s", logged)
	}
	dial := ds.reportingDial(connectorSQL, netguard.NewDialer(testPolicy(t, netguard.Config{}), fixedResolver{"127.0.0.1", "169.254.169.254"}, nil).DialContext)
	_, _ = dial(context.Background(), "tcp", "db.internal.example.com:5432")
	if logged := logger.text(); strings.Contains(logged, "127.0.0.1") || !strings.Contains(logged, "db.internal.example.com") {
		t.Errorf("refusal line = %s, want the host and not its address", logged)
	}
}

// fixedResolver resolves every host to its addresses.
type fixedResolver []string

func (r fixedResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	out := make([]netip.Addr, 0, len(r))
	for _, a := range r {
		out = append(out, netip.MustParseAddr(a))
	}
	return out, nil
}

func assertRefusalLine(t *testing.T, line logEntry, want map[string]any) {
	t.Helper()
	if line.level != "warn" {
		t.Errorf("level = %s, want warn", line.level)
	}
	for k, v := range want {
		if line.fields[k] != v {
			t.Errorf("%s = %v, want %v (line %+v)", k, line.fields[k], v, line.fields)
		}
	}
}
