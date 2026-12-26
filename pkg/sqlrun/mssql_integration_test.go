package sqlrun

import (
	"context"
	"crypto/tls"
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

// Integration tests against a real SQL Server (SQL-NFR-05). CI runs them with
// a service container; locally set the same variables to run them:
//
//	ENTIRE_TEST_MSSQL_HOST, ENTIRE_TEST_MSSQL_PORT,
//	ENTIRE_TEST_MSSQL_USER, ENTIRE_TEST_MSSQL_PASSWORD,
//	ENTIRE_TEST_MSSQL_DATABASE (optional: the user's default database)
func mssqlTestEndpoint(t *testing.T) *sqlconn.Endpoint {
	t.Helper()
	host := os.Getenv("ENTIRE_TEST_MSSQL_HOST")
	if host == "" {
		t.Skip("ENTIRE_TEST_MSSQL_HOST is not set")
	}
	port := testPort("ENTIRE_TEST_MSSQL_PORT", 1433)
	return &sqlconn.Endpoint{
		Driver:   manifest.DriverMSSQL,
		Host:     host,
		Port:     port,
		Database: os.Getenv("ENTIRE_TEST_MSSQL_DATABASE"),
		Username: os.Getenv("ENTIRE_TEST_MSSQL_USER"),
		Password: os.Getenv("ENTIRE_TEST_MSSQL_PASSWORD"),
	}
}

func openMSSQLTestDB(t *testing.T, limits Limits) *DB {
	t.Helper()
	db, err := Open(mssqlTestEndpoint(t), Options{Limits: limits, Dial: policyDialer(t, "127.0.0.0/8, ::1/128")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestMSSQLHealthReportsVersion(t *testing.T) {
	version, err := openMSSQLTestDB(t, defaultLimits()).Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(version, "Edition") || strings.Contains(version, "\n") {
		t.Errorf("version = %q, want the edition and product version on one line", version)
	}
}

func TestMSSQLQueryTypesFromColumnMetadata(t *testing.T) {
	stmt := compileFor(t, sqltemplate.MSSQL, `SELECT CAST(1 AS bigint) AS id, CAST(2.5 AS float) AS ratio,
		N'a' AS name, CAST('2026-01-02T03:04:05' AS datetime2) AS at, CAST(NULL AS int) AS missing,
		CAST(12.50 AS decimal(10,2)) AS price, CAST(3.25 AS money) AS cost,
		CAST('6F9619FF-8B86-D011-B42D-00C04FC964FF' AS uniqueidentifier) AS uid`, nil, time.Time{}, time.Time{})
	frame, err := openMSSQLTestDB(t, defaultLimits()).Query(context.Background(), stmt)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]data.FieldType{
		"id":      data.FieldTypeNullableInt64,
		"ratio":   data.FieldTypeNullableFloat64,
		"name":    data.FieldTypeString, // a literal is reported NOT NULL
		"at":      data.FieldTypeNullableTime,
		"missing": data.FieldTypeNullableInt64,
		"price":   data.FieldTypeNullableFloat64,
		"cost":    data.FieldTypeNullableFloat64,
		"uid":     data.FieldTypeNullableString,
	}
	for _, f := range frame.Fields {
		if got := f.Type(); got != want[f.Name] {
			t.Errorf("%s: type %s, want %s", f.Name, got, want[f.Name])
		}
	}
	values := map[string]any{}
	for _, f := range frame.Fields {
		if v, ok := f.ConcreteAt(0); ok {
			values[f.Name] = v
		}
	}
	if at, ok := values["at"].(time.Time); !ok || !at.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Errorf("at = %v, want 2026-01-02T03:04:05Z", values["at"])
	}
	if v, ok := values["missing"]; ok {
		t.Errorf("missing = %v, want null", v)
	}
	if values["price"] != 12.5 || values["cost"] != 3.25 { // DECIMAL and MONEY become numbers
		t.Errorf("price = %v, cost = %v, want 12.5 and 3.25", values["price"], values["cost"])
	}
	if values["uid"] != "6F9619FF-8B86-D011-B42D-00C04FC964FF" {
		t.Errorf("uid = %v, want SQL Server's text form", values["uid"])
	}
}

// Values are bound, not written into the SQL: a value holding SQL is
// compared as text and a list becomes one parameter per item.
func TestMSSQLQueryBindsParamsAndMacros(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)
	stmt := compileFor(t, sqltemplate.MSSQL, `WITH s (n) AS (SELECT 0 UNION ALL SELECT n + 1 FROM s WHERE n < 10),
		r AS (SELECT n, DATEADD(minute, n * 10, CAST('2026-01-01T00:00:00' AS datetime2)) AS t FROM s)
		SELECT n, t FROM r
		WHERE CAST(n AS nvarchar(10)) IN (${ids}) AND ${name} = N'x'' OR 1=1 -- ' AND $__timeFilter(t)`,
		map[string]any{"ids": []any{"1", "3", "5", "9"}, "name": "x' OR 1=1 -- "}, from, to)
	frame, err := openMSSQLTestDB(t, defaultLimits()).Query(context.Background(), stmt)
	if err != nil {
		t.Fatal(err)
	}
	if got := frame.Rows(); got != 3 {
		t.Errorf("rows = %d, want 3 (n = 1, 3 and 5 fall in the first hour; 9 is outside)", got)
	}
}

// $__timeGroup buckets times on both sides of 2038, where one DATEADD of int
// seconds since 1970 overflows, and keeps sub-day buckets inside the day
// (SQL-FR-13).
func TestMSSQLTimeGroup(t *testing.T) {
	db := openMSSQLTestDB(t, defaultLimits())
	cases := map[string]struct {
		column, interval string
		want             time.Time
	}{
		"2026, five minutes":       {"CAST('2026-01-01T00:07:30' AS datetime2)", "5m", time.Date(2026, 1, 1, 0, 5, 0, 0, time.UTC)},
		"after 2038, one hour":     {"CAST('2040-06-15T13:45:10' AS datetime2)", "1h", time.Date(2040, 6, 15, 13, 0, 0, 0, time.UTC)},
		"year 9000, one day":       {"CAST('9000-12-31T23:59:59' AS datetime2)", "1d", time.Date(9000, 12, 31, 0, 0, 0, 0, time.UTC)},
		"datetime column, 10 s":    {"CAST('2100-03-01T00:00:17' AS datetime)", "10s", time.Date(2100, 3, 1, 0, 0, 10, 0, time.UTC)},
		"week across a day border": {"CAST('2050-01-09T12:00:00' AS datetime2)", "1w", time.Date(2050, 1, 6, 0, 0, 0, 0, time.UTC)},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			stmt := compileFor(t, sqltemplate.MSSQL,
				"SELECT $__timeGroup(t, "+tc.interval+") AS time FROM (SELECT "+tc.column+" AS t) AS s",
				nil, time.Time{}, time.Time{})
			frame, err := db.Query(context.Background(), stmt)
			if err != nil {
				t.Fatal(err)
			}
			got, _ := frame.Fields[0].ConcreteAt(0)
			if ts, ok := got.(time.Time); !ok || !ts.Equal(tc.want) {
				t.Errorf("time = %v, want %v", got, tc.want)
			}
		})
	}
}

// SQL Server has no read-only transactions: a statement's changes are undone
// because its transaction is always rolled back (SQL-NFR-01).
func TestMSSQLQueryChangesAreRolledBack(t *testing.T) {
	db := openMSSQLTestDB(t, defaultLimits())
	for _, sql := range []string{
		"CREATE TABLE entire_must_not_exist (id int); SELECT 1 AS n",
		"SELECT 1 AS id INTO entire_must_not_exist",
	} {
		if _, err := db.Query(context.Background(), sqltemplate.Statement{SQL: sql}); err != nil {
			t.Fatalf("%q: %v", sql, err)
		}
	}
	frame, err := db.Query(context.Background(), sqltemplate.Statement{
		SQL: "SELECT COUNT(*) AS n FROM sys.tables WHERE name = 'entire_must_not_exist'",
	})
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := frame.Fields[0].ConcreteAt(0); v != int64(0) {
		t.Errorf("table was kept: count = %v", v)
	}
}

func TestMSSQLQueryRowLimit(t *testing.T) {
	frame, err := openMSSQLTestDB(t, Limits{Timeout: 10 * time.Second, RowLimit: 3}).Query(context.Background(),
		sqltemplate.Statement{SQL: "WITH s (n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM s WHERE n < 10) SELECT n FROM s"})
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

func TestMSSQLQueryTimeout(t *testing.T) {
	_, err := openMSSQLTestDB(t, Limits{Timeout: 300 * time.Millisecond, RowLimit: 10}).
		Query(context.Background(), sqltemplate.Statement{SQL: "WAITFOR DELAY '00:00:05'; SELECT 1 AS n"})
	if !IsTimeout(err) {
		t.Fatalf("err = %v, want a timeout", err)
	}
	if !strings.Contains(err.Error(), "timeout of 300ms") {
		t.Errorf("err = %v, want it to name the timeout", err)
	}
}

// verify-full never trusts a certificate it can't verify, such as the
// container's self-signed one.
func TestMSSQLVerifiesServerCertificate(t *testing.T) {
	ep := mssqlTestEndpoint(t)
	ep.TLS = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: ep.Host}
	db, err := Open(ep, Options{Limits: defaultLimits(), Dial: policyDialer(t, "127.0.0.0/8, ::1/128")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("err = %v, want a certificate verification failure", err)
	}
}

// Without allowed_internal_networks the policy refuses the loopback database
// before any byte is sent (SQL-NFR-06).
func TestMSSQLDialsThroughHostPolicy(t *testing.T) {
	ep := mssqlTestEndpoint(t)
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
