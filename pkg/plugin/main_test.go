package plugin

import (
	"os"
	"testing"

	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
)

// TestMain lets tests reach plain-http httptest servers on loopback, which the
// default host policy refuses (SEC-FR-01, SEC-FR-02). Tests of the policy
// itself swap it out.
func TestMain(m *testing.M) {
	p, err := netguard.Parse(netguard.Config{AllowedInternalNetworks: "127.0.0.0/8, ::1", AllowHTTP: true})
	if err != nil {
		panic(err)
	}
	HostPolicy = p
	os.Exit(m.Run())
}

func testPolicy(t *testing.T, c netguard.Config) *netguard.Policy {
	t.Helper()
	p, err := netguard.Parse(c)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// withHostPolicy replaces the package policy for one test.
func withHostPolicy(t *testing.T, p *netguard.Policy) {
	t.Helper()
	prev := HostPolicy
	HostPolicy = p
	t.Cleanup(func() { HostPolicy = prev })
}
