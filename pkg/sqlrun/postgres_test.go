package sqlrun

import (
	"context"
	"crypto/tls"
	"maps"
	"net"
	"testing"
	"time"

	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqlconn"
)

func noDial(context.Context, string, string) (net.Conn, error) { return nil, net.ErrClosed }

func testOptions() Options {
	return Options{Limits: Limits{Timeout: 30 * time.Second, RowLimit: 100}, Dial: noDial}
}

func postgresEndpoint() *sqlconn.Endpoint {
	return &sqlconn.Endpoint{
		Driver:   manifest.DriverPostgres,
		Host:     "db.example.com",
		Port:     6543,
		Database: "metrics",
		Username: "reader",
		Password: "s3cret",
		TLS:      &tls.Config{MinVersion: tls.VersionTLS12, ServerName: "db.example.com"},
	}
}

// The Grafana server's PG* variables, service file and password file must not
// change where a user's connection goes, how it authenticates or its session.
func TestPostgresConfigIgnoresServerEnvironment(t *testing.T) {
	t.Setenv("PGHOST", "attacker.example.com")
	t.Setenv("PGPORT", "1")
	t.Setenv("PGDATABASE", "postgres")
	t.Setenv("PGUSER", "admin")
	t.Setenv("PGPASSWORD", "server-password")
	t.Setenv("PGSSLMODE", "prefer")
	t.Setenv("PGAPPNAME", "other")
	t.Setenv("PGOPTIONS", "-c default_transaction_read_only=off")
	t.Setenv("PGTARGETSESSIONATTRS", "read-write")
	t.Setenv("PGCONNECT_TIMEOUT", "600")

	ep := postgresEndpoint()
	cfg, err := postgresConfig(ep, testOptions())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != ep.Host || cfg.Port != 6543 || cfg.Database != "metrics" || cfg.User != "reader" || cfg.Password != "s3cret" {
		t.Errorf("target = %s:%d/%s as %s, want the endpoint's", cfg.Host, cfg.Port, cfg.Database, cfg.User)
	}
	if cfg.TLSConfig != ep.TLS {
		t.Error("TLS config is not the endpoint's")
	}
	if cfg.Fallbacks != nil {
		t.Errorf("fallbacks = %d, want none (they would retry without TLS)", len(cfg.Fallbacks))
	}
	if cfg.ValidateConnect != nil || cfg.AfterConnect != nil {
		t.Error("connect hooks from the environment are kept")
	}
	if cfg.ConnectTimeout != maxConnectTimeout {
		t.Errorf("connect timeout = %v, want %v", cfg.ConnectTimeout, maxConnectTimeout)
	}
	want := map[string]string{
		"application_name":              "grafana-entire",
		"default_transaction_read_only": "on",
		"statement_timeout":             "30000",
	}
	if !maps.Equal(cfg.RuntimeParams, want) {
		t.Errorf("session defaults = %v, want %v", cfg.RuntimeParams, want)
	}
}

func TestPostgresConfigWithoutTLS(t *testing.T) {
	ep := postgresEndpoint()
	ep.TLS = nil
	cfg, err := postgresConfig(ep, testOptions())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TLSConfig != nil || cfg.Fallbacks != nil {
		t.Errorf("TLS = %v, fallbacks = %v; want plain connection without fallbacks", cfg.TLSConfig, cfg.Fallbacks)
	}
}

// The host reaches the policy dialer unresolved, so the dialer checks the
// address it connects to.
func TestPostgresConfigLeavesResolvingToTheDialer(t *testing.T) {
	var dialed string
	opts := testOptions()
	opts.Dial = func(_ context.Context, _, addr string) (net.Conn, error) {
		dialed = addr
		return nil, net.ErrClosed
	}
	cfg, err := postgresConfig(postgresEndpoint(), opts)
	if err != nil {
		t.Fatal(err)
	}
	hosts, err := cfg.LookupFunc(context.Background(), "db.example.com")
	if err != nil || len(hosts) != 1 || hosts[0] != "db.example.com" {
		t.Fatalf("lookup = %v, %v; want the host unchanged", hosts, err)
	}
	_, _ = cfg.DialFunc(context.Background(), "tcp", "db.example.com:6543")
	if dialed != "db.example.com:6543" {
		t.Errorf("dialed %q through the configured dialer, want db.example.com:6543", dialed)
	}
}

func TestPostgresSessionTimeoutFollowsLimits(t *testing.T) {
	got := postgresSessionDefaults(Limits{Timeout: 1500 * time.Millisecond})["statement_timeout"]
	if got != "1500" {
		t.Errorf("statement_timeout = %q, want 1500", got)
	}
}
