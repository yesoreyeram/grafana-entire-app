package sqlrun

import (
	"context"
	"database/sql"
	"net"
	"testing"
	"time"

	mssql "github.com/microsoft/go-mssqldb"
	"github.com/microsoft/go-mssqldb/msdsn"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqlconn"
)

func mssqlEndpoint() *sqlconn.Endpoint {
	ep := postgresEndpoint()
	ep.Driver = manifest.DriverMSSQL
	ep.Port = 1444
	return ep
}

// The configuration comes from the endpoint and is written out in full: the
// driver's defaults would trust any server certificate.
func TestMSSQLConfigFromEndpoint(t *testing.T) {
	ep := mssqlEndpoint()
	cfg := mssqlConfig(ep, testOptions())

	if cfg.Host != "db.example.com" || cfg.Port != 1444 || cfg.Database != "metrics" || cfg.User != "reader" || cfg.Password != "s3cret" {
		t.Errorf("target = %s:%d/%s as %s, want the endpoint's", cfg.Host, cfg.Port, cfg.Database, cfg.User)
	}
	if cfg.Encryption != msdsn.EncryptionRequired || cfg.TLSConfig == nil || cfg.TLSConfig.ServerName != "db.example.com" {
		t.Errorf("encryption = %v, TLS = %+v, want required with the endpoint's verifying config", cfg.Encryption, cfg.TLSConfig)
	}
	if cfg.TLSConfig == ep.TLS {
		t.Error("TLS config is shared with the endpoint; the driver may change it")
	}
	if cfg.TLSConfig.InsecureSkipVerify || cfg.TrustServerCertificate {
		t.Error("the server certificate is not verified")
	}
	if cfg.Instance != "" || len(cfg.Protocols) != 1 || cfg.Protocols[0] != "tcp" {
		t.Errorf("instance %q, protocols %v: want TCP only, without SQL Browser lookups", cfg.Instance, cfg.Protocols)
	}
	if len(cfg.Parameters) != 0 {
		t.Errorf("parameters = %v, want none (no authenticator or other driver options)", cfg.Parameters)
	}
	if cfg.AppName != applicationName || cfg.Workstation != "" {
		t.Errorf("app %q, workstation %q: want %q and no Grafana host name", cfg.AppName, cfg.Workstation, applicationName)
	}
	if cfg.DialTimeout != maxConnectTimeout || cfg.Encoding.Timezone != time.UTC {
		t.Errorf("dial timeout %v, time zone %v", cfg.DialTimeout, cfg.Encoding.Timezone)
	}
}

func TestMSSQLConfigWithoutTLS(t *testing.T) {
	ep := mssqlEndpoint()
	ep.TLS = nil
	cfg := mssqlConfig(ep, testOptions())
	if cfg.Encryption != msdsn.EncryptionDisabled || cfg.TLSConfig != nil {
		t.Errorf("encryption = %v, TLS = %v, want disabled", cfg.Encryption, cfg.TLSConfig)
	}
}

// The driver dials through the policy dialer it was given (SQL-NFR-06), with
// the host name unresolved so the policy checks the address it resolves.
func TestMSSQLDialsThroughOptions(t *testing.T) {
	var dialed string
	opts := testOptions()
	opts.Dial = func(ctx context.Context, _, addr string) (net.Conn, error) {
		dialed = addr
		if _, ok := ctx.Deadline(); !ok {
			t.Error("dial has no deadline")
		}
		return nil, net.ErrClosed
	}
	db, err := Open(mssqlEndpoint(), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Check(context.Background()); err == nil {
		t.Fatal("Check succeeded without a database")
	}
	if dialed != "db.example.com:1444" {
		t.Errorf("dialed %q, want db.example.com:1444 through the configured dialer", dialed)
	}
}

func TestMSSQLDialerIsHostDialer(t *testing.T) {
	var d any = mssqlDialer{host: "db.example.com"}
	hd, ok := d.(mssql.HostDialer)
	if !ok || hd.HostName() != "db.example.com" {
		t.Error("the dialer must be a HostDialer so the driver doesn't resolve names itself")
	}
}

func TestUniqueIdentifierToString(t *testing.T) {
	// SQL Server sends the first three groups little-endian.
	wire := []byte{0xFF, 0x19, 0x96, 0x6F, 0x86, 0x8B, 0x11, 0xD0, 0xB4, 0x2D, 0x00, 0xC0, 0x4F, 0xC9, 0x64, 0xFF}
	var id mssql.NullUniqueIdentifier
	if err := id.Scan(wire); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		in      any
		want    *string
		wantErr bool
	}{
		{"value", &id, strPtr("6F9619FF-8B86-D011-B42D-00C04FC964FF"), false},
		{"null", &mssql.NullUniqueIdentifier{}, nil, false},
		{"wrong input", &sql.NullString{}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := uniqueIdentifierToString(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			s := got.(*string)
			if (s == nil) != (tt.want == nil) || (s != nil && *s != *tt.want) {
				t.Errorf("got %v, want %v", s, tt.want)
			}
		})
	}
}
