package sqlrun

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// The configuration comes from the endpoint, and the driver features that
// reach past the query (local files, weak password methods, plaintext
// fallback, client-side interpolation, several statements) are off.
func TestMySQLConfigFromEndpoint(t *testing.T) {
	ep := postgresEndpoint()
	ep.Driver = manifest.DriverMySQL
	ep.Port = 3307
	cfg := mysqlConfig(ep, testOptions())

	if cfg.Net != "tcp" || cfg.Addr != "db.example.com:3307" || cfg.DBName != "metrics" || cfg.User != "reader" || cfg.Passwd != "s3cret" {
		t.Errorf("target = %s %s/%s as %s, want the endpoint's", cfg.Net, cfg.Addr, cfg.DBName, cfg.User)
	}
	if cfg.TLS != ep.TLS || cfg.TLSConfig != "" {
		t.Error("TLS config is not the endpoint's")
	}
	if cfg.Timeout != maxConnectTimeout {
		t.Errorf("connect timeout = %v, want %v", cfg.Timeout, maxConnectTimeout)
	}
	unsafe := map[string]bool{
		"AllowAllFiles":            cfg.AllowAllFiles,
		"AllowCleartextPasswords":  cfg.AllowCleartextPasswords,
		"AllowFallbackToPlaintext": cfg.AllowFallbackToPlaintext,
		"AllowOldPasswords":        cfg.AllowOldPasswords,
		"InterpolateParams":        cfg.InterpolateParams,
		"MultiStatements":          cfg.MultiStatements,
	}
	for name, on := range unsafe {
		if on {
			t.Errorf("%s is on", name)
		}
	}
	if !cfg.ParseTime {
		t.Error("ParseTime is off: time columns would be text")
	}
	if len(cfg.Params) != 0 {
		t.Errorf("session parameters = %v, want none", cfg.Params)
	}
}

// IPv6 hosts are bracketed in the address.
func TestMySQLConfigIPv6Address(t *testing.T) {
	ep := postgresEndpoint()
	ep.Host, ep.Port = "2001:db8::1", 3306
	if got := mysqlConfig(ep, testOptions()).Addr; got != "[2001:db8::1]:3306" {
		t.Errorf("addr = %q, want [2001:db8::1]:3306", got)
	}
}

// The driver dials through the policy dialer it was given (SQL-NFR-06).
func TestMySQLConfigDialsThroughOptions(t *testing.T) {
	var dialed string
	opts := testOptions()
	opts.Dial = func(_ context.Context, _, addr string) (net.Conn, error) {
		dialed = addr
		return nil, net.ErrClosed
	}
	ep := postgresEndpoint()
	ep.Driver = manifest.DriverMySQL
	db, err := Open(ep, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Check(context.Background()); err == nil {
		t.Fatal("Check succeeded without a database")
	}
	if dialed != "db.example.com:6543" {
		t.Errorf("dialed %q, want db.example.com:6543 through the configured dialer", dialed)
	}
}

func TestDecimalToFloat(t *testing.T) {
	tests := []struct {
		name    string
		in      any
		want    *float64
		wantErr bool
	}{
		{"number", &sql.NullString{String: "12.50", Valid: true}, ptr(12.5), false},
		{"negative", &sql.NullString{String: "-0.001", Valid: true}, ptr(-0.001), false},
		{"null", &sql.NullString{}, nil, false},
		{"not a number", &sql.NullString{String: "abc", Valid: true}, nil, true},
		{"wrong input", "12.5", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decimalToFloat(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			f := got.(*float64)
			if (f == nil) != (tt.want == nil) || (f != nil && *f != *tt.want) {
				t.Errorf("got %v, want %v", f, tt.want)
			}
		})
	}
}

func ptr(f float64) *float64 { return &f }

// A statement stopped by MySQL's max_execution_time or MariaDB's
// max_statement_time is a timeout; other database errors are not.
func TestIsTimeoutMySQLErrors(t *testing.T) {
	tests := []struct {
		number uint16
		want   bool
	}{
		{mysqlQueryTimeout, true},
		{mariadbQueryTimeout, true},
		{1146, false}, // table doesn't exist
	}
	for _, tt := range tests {
		err := fmt.Errorf("query: %w", &mysql.MySQLError{Number: tt.number, Message: "x"})
		if got := IsTimeout(err); got != tt.want {
			t.Errorf("IsTimeout(error %d) = %v, want %v", tt.number, got, tt.want)
		}
	}
}
