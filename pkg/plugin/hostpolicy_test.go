package plugin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
)

// SEC-FR-01: the host policy applies to queries, health checks and redirects.

// hostPolicyRefusal is what every user is told: the refused host can come from
// the upstream's redirect, so only the log and the inspect route name it
// (SEC-INSP-10).
const hostPolicyRefusal = "upstream request failed: host policy" + hostPolicyHint

func TestDefaultHostPolicyRefusesLoopbackUpstream(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	ds := newDSWith(t, testDeps(t).withPolicy(t, netguard.Config{}), srv.URL, map[string]any{}, nil)

	res := run(t, ds, `{"queryId":"raw"}`)
	if res.Error == nil || !strings.Contains(res.Error.Error(), "host policy") || res.Status != backend.StatusForbidden {
		t.Fatalf("query = %v (status %d), want a 403 host policy refusal", res.Error, res.Status)
	}
	if detail := inspectedError(t, ds, `{"queryId":"raw"}`); !strings.Contains(detail, "loopback") {
		t.Errorf("detail = %q, want the loopback rule", detail)
	}
	m, err := manifest.Parse(`{"name":"demo","health":{"path":"/health"},"queries":[{"id":"raw","request":{"path":"/stats"}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	ds.source = staticSource{m}
	health, _ := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
	if health.Status != backend.HealthStatusError || !strings.Contains(health.Message, "host policy") {
		t.Errorf("health = %+v, want a host policy refusal", health)
	}
	if hits != 0 {
		t.Errorf("upstream received %d requests, want none", hits)
	}
}

func TestHostPolicyIsCheckedOnEveryRedirect(t *testing.T) {
	target := newRecorder(t)
	byName := func(u string) string { return strings.Replace(u, "127.0.0.1", "localhost", 1) }
	tests := []struct {
		name   string
		byName bool // call the redirector as localhost instead of 127.0.0.1
		target string
		policy netguard.Config
		want   string
	}{
		{"redirect to a denied host", false, byName(target.srv.URL), netguard.Config{DeniedHosts: "localhost", AllowedInternalNetworks: "127.0.0.0/8", AllowHTTP: true}, "denied host"},
		{"redirect to cloud metadata", false, "http://169.254.169.254", netguard.Config{AllowedInternalNetworks: "127.0.0.0/8", AllowHTTP: true}, "metadata"},
		{"redirect outside the allow-list", true, target.srv.URL, netguard.Config{AllowedHosts: "localhost", AllowedInternalNetworks: "127.0.0.0/8", AllowHTTP: true}, "not in the allowed hosts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			from := redirector(t, tt.target).URL
			if tt.byName {
				from = byName(from)
			}
			ds := newDSWith(t, testDeps(t).withPolicy(t, tt.policy), from, map[string]any{}, nil)
			res := run(t, ds, `{"queryId":"raw"}`)
			if res.Error == nil || res.Error.Error() != hostPolicyRefusal {
				t.Fatalf("query error = %v, want %q", res.Error, hostPolicyRefusal)
			}
			if detail := inspectedError(t, ds, `{"queryId":"raw"}`); !strings.Contains(detail, tt.want) {
				t.Fatalf("detail = %q, want %q", detail, tt.want)
			}
		})
	}
	if target.hits.Load() != 0 {
		t.Errorf("redirect target received %d requests, want none", target.hits.Load())
	}
}

func TestAllowListedUpstreamIsReached(t *testing.T) {
	target := newRecorder(t)
	allowListed := netguard.Config{AllowedHosts: "127.0.0.1", AllowedInternalNetworks: "127.0.0.1", AllowHTTP: true}
	ds := newDSWith(t, testDeps(t).withPolicy(t, allowListed), target.srv.URL, map[string]any{}, nil)
	if res := run(t, ds, `{"queryId":"raw"}`); res.Error != nil {
		t.Fatalf("query failed: %v", res.Error)
	}
}

// SEC-FR-02: without allow_http only https is sent, also after a redirect.
func TestHTTPSRequiredUnlessAdminAllowsHTTP(t *testing.T) {
	target := newRecorder(t)
	tlsUpstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(tlsUpstream.Close)
	downgrade := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.srv.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(downgrade.Close)
	// The test servers' certificates are self-signed.
	tlsSettings := func() map[string]any { return map[string]any{"tlsSkipVerify": true} }
	httpsOnly := netguard.Config{AllowedInternalNetworks: "127.0.0.0/8"}

	tests := []struct {
		name     string
		url      string
		jsonData map[string]any
		policy   netguard.Config
		want     string // "" means the query succeeds
	}{
		{"http refused by default", target.srv.URL, map[string]any{}, httpsOnly, "plain http is not allowed"},
		{"https to http redirect refused", downgrade.URL, tlsSettings(), httpsOnly, "plain http is not allowed"},
		{"https allowed", tlsUpstream.URL, tlsSettings(), httpsOnly, ""},
		{"http allowed by the admin", target.srv.URL, map[string]any{}, netguard.Config{AllowedInternalNetworks: "127.0.0.0/8", AllowHTTP: true}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := target.hits.Load()
			ds := newDSWith(t, testDeps(t).withPolicy(t, tt.policy), tt.url, tt.jsonData, nil)
			res := run(t, ds, `{"queryId":"raw"}`)
			if tt.want == "" {
				if res.Error != nil {
					t.Fatalf("query failed: %v", res.Error)
				}
				return
			}
			if res.Error == nil || res.Error.Error() != hostPolicyRefusal || res.Status != backend.StatusForbidden {
				t.Fatalf("query = %v (status %d), want a 403 %q", res.Error, res.Status, hostPolicyRefusal)
			}
			if detail := inspectedError(t, ds, `{"queryId":"raw"}`); !strings.Contains(detail, tt.want) {
				t.Errorf("detail = %q, want %q", detail, tt.want)
			}
			if target.hits.Load() != before {
				t.Error("the http upstream was called")
			}
		})
	}
}

func TestHealthCheckRequiresHTTPS(t *testing.T) {
	target := newRecorder(t)
	ds := newDSWith(t, testDeps(t).withPolicy(t, netguard.Config{AllowedInternalNetworks: "127.0.0.0/8"}), target.srv.URL, map[string]any{}, nil)
	m, err := manifest.Parse(`{"name":"demo","health":{"path":"/health"},"queries":[{"id":"raw","request":{"path":"/stats"}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	ds.source = staticSource{m}
	health, _ := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
	if health.Status != backend.HealthStatusError || health.Message != hostPolicyRefusal {
		t.Errorf("health = %+v, want an http refusal", health)
	}
	if target.hits.Load() != 0 {
		t.Errorf("upstream received %d requests, want none", target.hits.Load())
	}
}

func TestInvalidHostPolicyFailsEveryConnection(t *testing.T) {
	d := testDeps(t)
	d.policy = netguard.Load(func(k string) string {
		if k == netguard.EnvDeniedHosts {
			return "10.0.0.0/99"
		}
		return ""
	})
	ds := newDSWith(t, d, "https://api.example.com", map[string]any{}, nil)
	res := run(t, ds, `{"queryId":"raw"}`)
	if res.Error == nil || !strings.Contains(res.Error.Error(), "denied_hosts") {
		t.Fatalf("query error = %v, want the policy config error", res.Error)
	}
}
