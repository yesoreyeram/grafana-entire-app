package sqlrun

import (
	"context"
	"crypto/tls"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqlconn"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqltemplate"
)

// Integration tests against a real ClickHouse server (SQL-NFR-05). CI runs
// them with a service container; locally set the same variables to run them:
//
//	ENTIRE_TEST_CLICKHOUSE_HOST, ENTIRE_TEST_CLICKHOUSE_PORT (native protocol),
//	ENTIRE_TEST_CLICKHOUSE_USER, ENTIRE_TEST_CLICKHOUSE_PASSWORD,
//	ENTIRE_TEST_CLICKHOUSE_DATABASE (optional: the user's default database)
//
// The user needs a profile that allows writes (readonly 0), so the tests show
// that Entire itself makes every statement read-only.
func clickhouseTestEndpoint(t *testing.T) *sqlconn.Endpoint {
	t.Helper()
	host := os.Getenv("ENTIRE_TEST_CLICKHOUSE_HOST")
	if host == "" {
		t.Skip("ENTIRE_TEST_CLICKHOUSE_HOST is not set")
	}
	port, err := strconv.Atoi(os.Getenv("ENTIRE_TEST_CLICKHOUSE_PORT"))
	if err != nil {
		port = 9000
	}
	return &sqlconn.Endpoint{
		Driver:   manifest.DriverClickHouse,
		Host:     host,
		Port:     port,
		Database: os.Getenv("ENTIRE_TEST_CLICKHOUSE_DATABASE"),
		Username: os.Getenv("ENTIRE_TEST_CLICKHOUSE_USER"),
		Password: os.Getenv("ENTIRE_TEST_CLICKHOUSE_PASSWORD"),
	}
}

func openClickHouseTestDB(t *testing.T, limits Limits) *DB {
	t.Helper()
	db, err := Open(clickhouseTestEndpoint(t), Options{Limits: limits, Dial: policyDialer(t, "127.0.0.0/8, ::1/128")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestClickHouseHealthReportsVersion(t *testing.T) {
	version, err := openClickHouseTestDB(t, defaultLimits()).Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if version == "" || strings.Count(version, ".") < 2 {
		t.Errorf("version = %q, want a ClickHouse version such as 25.8.1.1", version)
	}
}

func TestClickHouseQueryTypesFromColumnMetadata(t *testing.T) {
	stmt := compileFor(t, sqltemplate.ClickHouse, `SELECT toInt64(1) AS id, toUInt32(7) AS count, toFloat64(2.5) AS ratio,
		'a' AS name, toLowCardinality('b') AS level, toDateTime('2026-01-02 03:04:05', 'UTC') AS at,
		toDateTime64('2026-01-02 03:04:05.250', 3, 'UTC') AS at_ms, CAST(NULL AS Nullable(Int32)) AS missing,
		toDecimal64(12.50, 2) AS price, CAST(3.25 AS Nullable(Decimal(10, 2))) AS cost, true AS ok,
		CAST('z' AS Nullable(String)) AS label, CAST(toDateTime('2026-01-02 03:04:05', 'UTC') AS Nullable(DateTime('UTC'))) AS seen,
		toUUID('6f9619ff-8b86-d011-b42d-00c04fc964ff') AS uid`,
		nil, time.Time{}, time.Time{})
	frame, err := openClickHouseTestDB(t, defaultLimits()).Query(context.Background(), stmt)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]data.FieldType{
		"id":      data.FieldTypeInt64,
		"count":   data.FieldTypeUint32,
		"ratio":   data.FieldTypeFloat64,
		"name":    data.FieldTypeString,
		"level":   data.FieldTypeString,
		"at":      data.FieldTypeTime,
		"at_ms":   data.FieldTypeTime,
		"missing": data.FieldTypeNullableInt32,
		"price":   data.FieldTypeNullableFloat64,
		"cost":    data.FieldTypeNullableFloat64,
		"ok":      data.FieldTypeBool,
		"label":   data.FieldTypeNullableString,
		"seen":    data.FieldTypeNullableTime,
		"uid":     data.FieldTypeNullableString,
	}
	values := map[string]any{}
	for _, f := range frame.Fields {
		if got := f.Type(); got != want[f.Name] {
			t.Errorf("%s: type %s, want %s", f.Name, got, want[f.Name])
		}
		if v, ok := f.ConcreteAt(0); ok {
			values[f.Name] = v
		}
	}
	if at, ok := values["at"].(time.Time); !ok || !at.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Errorf("at = %v, want 2026-01-02T03:04:05Z", values["at"])
	}
	if at, ok := values["at_ms"].(time.Time); !ok || !at.Equal(time.Date(2026, 1, 2, 3, 4, 5, 250e6, time.UTC)) {
		t.Errorf("at_ms = %v, want 2026-01-02T03:04:05.25Z", values["at_ms"])
	}
	if v, ok := values["missing"]; ok {
		t.Errorf("missing = %v, want null", v)
	}
	if values["label"] != "z" || values["uid"] != "6f9619ff-8b86-d011-b42d-00c04fc964ff" {
		t.Errorf("label = %v, uid = %v, want z and the UUID's text form", values["label"], values["uid"])
	}
	if seen, ok := values["seen"].(time.Time); !ok || !seen.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Errorf("seen = %v, want 2026-01-02T03:04:05Z", values["seen"])
	}
	if values["price"] != 12.5 || values["cost"] != 3.25 { // Decimal columns become numbers
		t.Errorf("price = %v, cost = %v, want 12.5 and 3.25", values["price"], values["cost"])
	}
}

// Values are bound, not written into the SQL: a value holding SQL is
// compared as text and a list becomes one parameter per item.
func TestClickHouseQueryBindsParamsAndMacros(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)
	stmt := compileFor(t, sqltemplate.ClickHouse, `SELECT number AS n, toDateTime('2026-01-01 00:00:00', 'UTC') + number * 600 AS t
		FROM numbers(11)
		WHERE toString(number) IN (${ids}) AND ${name} = 'x\' OR 1=1 -- ' AND $__timeFilter(t)`,
		map[string]any{"ids": []any{"1", "3", "5", "9"}, "name": "x' OR 1=1 -- "}, from, to)
	frame, err := openClickHouseTestDB(t, defaultLimits()).Query(context.Background(), stmt)
	if err != nil {
		t.Fatal(err)
	}
	if got := frame.Rows(); got != 3 {
		t.Errorf("rows = %d, want 3 (n = 1, 3 and 5 fall in the first hour; 9 is outside)", got)
	}
}

func TestClickHouseTimeGroup(t *testing.T) {
	stmt := compileFor(t, sqltemplate.ClickHouse,
		`SELECT $__timeGroup(t, 5m) AS time FROM (SELECT toDateTime('2026-01-01 00:07:30', 'UTC') AS t)`,
		nil, time.Time{}, time.Time{})
	frame, err := openClickHouseTestDB(t, defaultLimits()).Query(context.Background(), stmt)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := frame.Fields[0].ConcreteAt(0)
	if ts, ok := got.(time.Time); !ok || !ts.Equal(time.Date(2026, 1, 1, 0, 5, 0, 0, time.UTC)) {
		t.Errorf("time = %v, want 2026-01-01T00:05:00Z", got)
	}
}

// ClickHouse has no transactions: every statement carries readonly=1, which
// refuses writes, DDL, table functions that reach other systems and attempts
// to switch the setting back (SQL-NFR-01).
func TestClickHouseQueryIsReadOnly(t *testing.T) {
	db := openClickHouseTestDB(t, defaultLimits())
	for _, sql := range []string{
		"CREATE TABLE entire_must_not_exist (id Int32) ENGINE = Memory",
		"SELECT * FROM url('http://127.0.0.1:8123/?query=SELECT+1', 'CSV')",
		"SELECT 1 AS n SETTINGS readonly = 0",
		"SELECT 1 AS n SETTINGS max_execution_time = 3600",
	} {
		_, err := db.Query(context.Background(), sqltemplate.Statement{SQL: sql})
		if err == nil || !strings.Contains(err.Error(), "readonly") {
			t.Errorf("%q: err = %v, want a readonly refusal", sql, err)
		}
	}
	frame, err := db.Query(context.Background(), sqltemplate.Statement{
		SQL: "SELECT count() AS n FROM system.tables WHERE name = 'entire_must_not_exist'",
	})
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := frame.Fields[0].ConcreteAt(0); v != uint64(0) {
		t.Errorf("table was created: count = %v", v)
	}
}

func TestClickHouseQueryRowLimit(t *testing.T) {
	frame, err := openClickHouseTestDB(t, Limits{Timeout: 10 * time.Second, RowLimit: 3}).Query(context.Background(),
		sqltemplate.Statement{SQL: "SELECT number AS n FROM numbers(10)"})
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

// The timeout is sent as max_execution_time, so the server stops the query
// itself (SQL-NFR-02); the context deadline backs it up.
func TestClickHouseQueryTimeout(t *testing.T) {
	_, err := openClickHouseTestDB(t, Limits{Timeout: time.Second, RowLimit: 10}).
		Query(context.Background(), sqltemplate.Statement{SQL: "SELECT count() FROM numbers_mt(1000000000000)"})
	if !IsTimeout(err) {
		t.Fatalf("err = %v, want a timeout", err)
	}
	if !strings.Contains(err.Error(), "timeout of 1s") {
		t.Errorf("err = %v, want it to name the timeout", err)
	}
}

// verify-full never trusts a certificate it can't verify; against a server
// without TLS on the native port the handshake fails before credentials go out.
func TestClickHouseVerifiesServerCertificate(t *testing.T) {
	ep := clickhouseTestEndpoint(t)
	ep.TLS = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: ep.Host}
	db, err := Open(ep, Options{Limits: defaultLimits(), Dial: policyDialer(t, "127.0.0.0/8, ::1/128")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "TLS handshake") {
		t.Fatalf("err = %v, want a TLS handshake failure", err)
	}
}

// Without allowed_internal_networks the policy refuses the loopback database
// before any byte is sent (SQL-NFR-06).
func TestClickHouseDialsThroughHostPolicy(t *testing.T) {
	ep := clickhouseTestEndpoint(t)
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
