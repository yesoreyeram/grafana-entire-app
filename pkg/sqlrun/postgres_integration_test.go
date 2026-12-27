package sqlrun

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqlconn"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqltemplate"
)

// Integration tests against a real PostgreSQL (SQL-NFR-05). CI runs them with
// a service container; locally set the same variables to run them:
//
//	ENTIRE_TEST_POSTGRES_HOST, ENTIRE_TEST_POSTGRES_PORT,
//	ENTIRE_TEST_POSTGRES_USER, ENTIRE_TEST_POSTGRES_PASSWORD,
//	ENTIRE_TEST_POSTGRES_DATABASE
func postgresTestEndpoint(t *testing.T) *sqlconn.Endpoint {
	t.Helper()
	host := os.Getenv("ENTIRE_TEST_POSTGRES_HOST")
	if host == "" {
		t.Skip("ENTIRE_TEST_POSTGRES_HOST is not set")
	}
	port := testPort("ENTIRE_TEST_POSTGRES_PORT", 5432)
	return &sqlconn.Endpoint{
		Driver:   manifest.DriverPostgres,
		Host:     host,
		Port:     port,
		Database: os.Getenv("ENTIRE_TEST_POSTGRES_DATABASE"),
		Username: os.Getenv("ENTIRE_TEST_POSTGRES_USER"),
		Password: os.Getenv("ENTIRE_TEST_POSTGRES_PASSWORD"),
	}
}

// testPort reads a test database's port from env, or fallback when it is
// unset or not a port. Scanning into a uint16 refuses values above 65535.
func testPort(env string, fallback uint16) uint16 {
	var port uint16
	if _, err := fmt.Sscan(os.Getenv(env), &port); err != nil || port == 0 {
		return fallback
	}
	return port
}

// policyDialer allows the test database's network (loopback or a container
// network) the way an admin would with allowed_internal_networks.
func policyDialer(t *testing.T, internal string) netguard.DialFunc {
	t.Helper()
	policy, err := netguard.Parse(netguard.Config{AllowedInternalNetworks: internal})
	if err != nil {
		t.Fatal(err)
	}
	return netguard.NewDialer(policy, net.DefaultResolver, (&net.Dialer{}).DialContext).DialContext
}

func openTestDB(t *testing.T, limits Limits) *DB {
	t.Helper()
	db, err := Open(postgresTestEndpoint(t), Options{Limits: limits, Dial: policyDialer(t, "127.0.0.0/8, ::1/128")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func defaultLimits() Limits { return Limits{Timeout: 10 * time.Second, RowLimit: 1000} }

func compile(t *testing.T, tmpl string, params map[string]any, from, to time.Time) sqltemplate.Statement {
	t.Helper()
	return compileFor(t, sqltemplate.Postgres, tmpl, params, from, to)
}

// compileFor compiles a template for a driver's dialect, as a query would.
func compileFor(t *testing.T, driver, tmpl string, params map[string]any, from, to time.Time) sqltemplate.Statement {
	t.Helper()
	d, err := sqltemplate.DialectFor(driver)
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := d.Compile(sqltemplate.Input{
		Template: tmpl, From: from, To: to, Interval: time.Minute,
		Lookup: func(name string) (any, bool, error) { v, ok := params[name]; return v, ok, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return stmt
}

func TestPostgresHealthReportsVersion(t *testing.T) {
	version, err := openTestDB(t, defaultLimits()).Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if version == "" || !strings.ContainsAny(version, "0123456789") {
		t.Errorf("version = %q, want a server version", version)
	}
}

func TestPostgresQueryTypesFromColumnMetadata(t *testing.T) {
	stmt := compile(t, `SELECT 1::int8 AS id, 2.5::float8 AS ratio, 'a'::text AS name, true AS ok,
		'2026-01-02T03:04:05Z'::timestamptz AS at, NULL::int4 AS missing`, nil, time.Time{}, time.Time{})
	frame, err := openTestDB(t, defaultLimits()).Query(context.Background(), stmt)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]data.FieldType{
		"id":      data.FieldTypeNullableInt64,
		"ratio":   data.FieldTypeNullableFloat64,
		"name":    data.FieldTypeNullableString,
		"ok":      data.FieldTypeNullableBool,
		"at":      data.FieldTypeNullableTime,
		"missing": data.FieldTypeNullableInt32,
	}
	for _, f := range frame.Fields {
		if got := f.Type(); got != want[f.Name] {
			t.Errorf("%s: type %s, want %s", f.Name, got, want[f.Name])
		}
	}
	at, _ := frame.Fields[4].ConcreteAt(0)
	if !at.(time.Time).Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Errorf("at = %v, want 2026-01-02T03:04:05Z", at)
	}
	if v, ok := frame.Fields[5].ConcreteAt(0); ok {
		t.Errorf("missing = %v, want null", v)
	}
}

// Values are bound, not written into the SQL: a value holding SQL is compared
// as text and a list becomes one parameter per item.
func TestPostgresQueryBindsParamsAndMacros(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)
	stmt := compile(t, `SELECT n, t FROM (
		SELECT n, timestamptz '2026-01-01T00:00:00Z' + n * interval '10 minutes' AS t
		FROM generate_series(0, 10) AS n) AS s
		WHERE n::text IN (${ids}) AND ${name} = 'x'' OR 1=1 --' AND $__timeFilter(t)`,
		map[string]any{"ids": []any{"1", "3", "5", "9"}, "name": "x' OR 1=1 --"}, from, to)
	frame, err := openTestDB(t, defaultLimits()).Query(context.Background(), stmt)
	if err != nil {
		t.Fatal(err)
	}
	if got := frame.Rows(); got != 3 {
		t.Errorf("rows = %d, want 3 (n = 1, 3 and 5 fall in the first hour; 9 is outside)", got)
	}
}

func TestPostgresQueryIsReadOnly(t *testing.T) {
	db := openTestDB(t, defaultLimits())
	for _, sql := range []string{
		"CREATE TABLE entire_must_not_exist (id int)",
		"SET TRANSACTION READ WRITE; CREATE TABLE entire_must_not_exist (id int)",
	} {
		if _, err := db.Query(context.Background(), sqltemplate.Statement{SQL: sql}); err == nil {
			t.Errorf("%q succeeded in a read-only transaction", sql)
		}
	}
	frame, err := db.Query(context.Background(), sqltemplate.Statement{SQL: "SELECT to_regclass('entire_must_not_exist')::text AS t"})
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := frame.Fields[0].ConcreteAt(0); ok {
		t.Errorf("table was created: %v", v)
	}
}

func TestPostgresQueryRowLimit(t *testing.T) {
	frame, err := openTestDB(t, Limits{Timeout: 10 * time.Second, RowLimit: 3}).
		Query(context.Background(), sqltemplate.Statement{SQL: "SELECT generate_series(1, 10) AS n"})
	if err != nil {
		t.Fatal(err)
	}
	if frame.Rows() != 3 {
		t.Errorf("rows = %d, want 3", frame.Rows())
	}
	if frame.Meta == nil || len(frame.Meta.Notices) == 0 || frame.Meta.Notices[0].Severity != data.NoticeSeverityWarning {
		t.Errorf("want a warning notice about the row limit, meta = %+v", frame.Meta)
	}
}

func TestPostgresQueryTimeout(t *testing.T) {
	_, err := openTestDB(t, Limits{Timeout: 300 * time.Millisecond, RowLimit: 10}).
		Query(context.Background(), sqltemplate.Statement{SQL: "SELECT pg_sleep(5)"})
	if !IsTimeout(err) {
		t.Fatalf("err = %v, want a timeout", err)
	}
	if !strings.Contains(err.Error(), "timeout of 300ms") {
		t.Errorf("err = %v, want it to name the timeout", err)
	}
}

// Without allowed_internal_networks the policy refuses the loopback database
// before any byte is sent (SQL-NFR-06).
func TestPostgresDialsThroughHostPolicy(t *testing.T) {
	ep := postgresTestEndpoint(t)
	ep.Host = "127.0.0.1"
	db, err := Open(ep, Options{Limits: defaultLimits(), Dial: policyDialer(t, "")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	_, err = db.Check(context.Background())
	if !netguard.IsBlocked(err) {
		t.Fatalf("err = %v, want a host policy refusal", err)
	}
}
