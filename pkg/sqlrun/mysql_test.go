package sqlrun

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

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
			got, err := decimalReader{}.toFloat(tt.in)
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

// The hook sees the text the database sent, not the rounded float64.
func TestWithholdDecimals(t *testing.T) {
	var seen []string
	var r decimalReader
	WithholdDecimals(func(decimal string) bool {
		seen = append(seen, decimal)
		return decimal == "9007199254740993"
	})(&r)
	for text, withheld := range map[string]bool{"9007199254740993": true, "1.5": false} {
		got, err := r.toFloat(&sql.NullString{String: text, Valid: true})
		if err != nil {
			t.Fatal(err)
		}
		if (got.(*float64) == nil) != withheld {
			t.Errorf("%s = %v, want withheld %v", text, got, withheld)
		}
	}
	if _, err := r.toFloat(&sql.NullString{}); err != nil || len(seen) != 2 {
		t.Errorf("hook saw %q (err %v), want the two values and no NULL", seen, err)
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

// fakeExecer records statements and answers each with the error its
// matching rule gives, if any.
type fakeExecer struct {
	failures map[string]error // statement prefix → error
	ran      []string
}

func (f *fakeExecer) ExecContext(_ context.Context, query string, _ ...any) (sql.Result, error) {
	f.ran = append(f.ran, query)
	for prefix, err := range f.failures {
		if strings.HasPrefix(query, prefix) {
			return nil, err
		}
	}
	return sqldriver.RowsAffected(0), nil
}

var unknownVariable = &mysql.MySQLError{Number: mysqlUnknownVariable, Message: "Unknown system variable"}

// Every statement makes the session read-only and sets the server-side
// timeout (SQL-NFR-07): MySQL's variable in milliseconds, or MariaDB's in
// seconds once the server refused MySQL's, remembered for the pool.
func TestMySQLSessionSetsReadOnlyAndTimeout(t *testing.T) {
	const (
		readOnly = "SET SESSION TRANSACTION READ ONLY"
		mysqlSet = "SET SESSION max_execution_time = 1500"
		mariaSet = "SET SESSION max_statement_time = 1.500"
	)
	tests := []struct {
		name     string
		failures map[string]error
		// want lists the statements of the first and the second statement's
		// preparation.
		want    [2][]string
		wantErr string
	}{
		{
			name: "mysql",
			want: [2][]string{{readOnly, mysqlSet}, {readOnly, mysqlSet}},
		},
		{
			name:     "mariadb, detected once",
			failures: map[string]error{"SET SESSION max_execution_time": unknownVariable},
			want:     [2][]string{{readOnly, mysqlSet, mariaSet}, {readOnly, mariaSet}},
		},
		{
			name: "neither variable",
			failures: map[string]error{
				"SET SESSION max_execution_time": unknownVariable,
				"SET SESSION max_statement_time": unknownVariable,
			},
			want:    [2][]string{{readOnly, mysqlSet, mariaSet}, {readOnly, mariaSet}},
			wantErr: "could not set the server-side statement timeout",
		},
		{
			name:     "other error is not taken for mariadb",
			failures: map[string]error{"SET SESSION max_execution_time": &mysql.MySQLError{Number: 1227, Message: "denied"}},
			want:     [2][]string{{readOnly, mysqlSet}, {readOnly, mysqlSet}},
			wantErr:  "could not set the server-side statement timeout",
		},
		{
			name:     "read-only refused",
			failures: map[string]error{readOnly: errors.New("refused")},
			want:     [2][]string{{readOnly}, {readOnly}},
			wantErr:  "could not make the session read-only",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &mysqlSession{}
			limits := Limits{Timeout: 1500 * time.Millisecond, RowLimit: 10}
			for i := range 2 {
				conn := &fakeExecer{failures: tt.failures}
				err := s.apply(context.Background(), conn, limits)
				if tt.wantErr == "" && err != nil {
					t.Fatalf("statement %d: %v", i+1, err)
				}
				if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
					t.Fatalf("statement %d: err = %v, want %q", i+1, err, tt.wantErr)
				}
				if !slices.Equal(conn.ran, tt.want[i]) {
					t.Errorf("statement %d ran %q, want %q", i+1, conn.ran, tt.want[i])
				}
			}
		})
	}
}

// The timeout is formatted from the duration in each server's unit.
func TestMySQLTimeoutStatements(t *testing.T) {
	tests := []struct {
		timeout      time.Duration
		mysql, maria string
	}{
		{30 * time.Second, "SET SESSION max_execution_time = 30000", "SET SESSION max_statement_time = 30.000"},
		{300 * time.Millisecond, "SET SESSION max_execution_time = 300", "SET SESSION max_statement_time = 0.300"},
		{120 * time.Second, "SET SESSION max_execution_time = 120000", "SET SESSION max_statement_time = 120.000"},
	}
	for _, tt := range tests {
		if got := mysqlTimeoutStatement(tt.timeout); got != tt.mysql {
			t.Errorf("mysql %v: %q, want %q", tt.timeout, got, tt.mysql)
		}
		if got := mariadbTimeoutStatement(tt.timeout); got != tt.maria {
			t.Errorf("mariadb %v: %q, want %q", tt.timeout, got, tt.maria)
		}
	}
}
