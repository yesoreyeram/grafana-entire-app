package sqlrun

import (
	"context"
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

// Integration tests against a real MySQL (SQL-NFR-05). CI runs them with a
// service container; locally set the same variables to run them:
//
//	ENTIRE_TEST_MYSQL_HOST, ENTIRE_TEST_MYSQL_PORT,
//	ENTIRE_TEST_MYSQL_USER, ENTIRE_TEST_MYSQL_PASSWORD,
//	ENTIRE_TEST_MYSQL_DATABASE
func mysqlTestEndpoint(t *testing.T) *sqlconn.Endpoint {
	t.Helper()
	host := os.Getenv("ENTIRE_TEST_MYSQL_HOST")
	if host == "" {
		t.Skip("ENTIRE_TEST_MYSQL_HOST is not set")
	}
	port, err := strconv.Atoi(os.Getenv("ENTIRE_TEST_MYSQL_PORT"))
	if err != nil {
		port = 3306
	}
	return &sqlconn.Endpoint{
		Driver:   manifest.DriverMySQL,
		Host:     host,
		Port:     port,
		Database: os.Getenv("ENTIRE_TEST_MYSQL_DATABASE"),
		Username: os.Getenv("ENTIRE_TEST_MYSQL_USER"),
		Password: os.Getenv("ENTIRE_TEST_MYSQL_PASSWORD"),
	}
}

func openMySQLTestDB(t *testing.T, limits Limits) *DB {
	t.Helper()
	db, err := Open(mysqlTestEndpoint(t), Options{Limits: limits, Dial: policyDialer(t, "127.0.0.0/8, ::1/128")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestMySQLHealthReportsVersion(t *testing.T) {
	version, err := openMySQLTestDB(t, defaultLimits()).Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if version == "" || !strings.ContainsAny(version, "0123456789") {
		t.Errorf("version = %q, want a server version", version)
	}
}

func TestMySQLQueryTypesFromColumnMetadata(t *testing.T) {
	stmt := compileFor(t, sqltemplate.MySQL, `SELECT CAST(1 AS SIGNED) AS id, CAST(2.5 AS DOUBLE) AS ratio,
		'a' AS name, TIMESTAMP('2026-01-02 03:04:05') AS at, CAST(NULL AS SIGNED) AS missing,
		CAST(12.50 AS DECIMAL(10,2)) AS price`, nil, time.Time{}, time.Time{})
	frame, err := openMySQLTestDB(t, defaultLimits()).Query(context.Background(), stmt)
	if err != nil {
		t.Fatal(err)
	}
	// The driver reports NOT NULL columns, so constants aren't nullable.
	want := map[string]data.FieldType{
		"id":      data.FieldTypeInt64,
		"ratio":   data.FieldTypeFloat64,
		"name":    data.FieldTypeString,
		"at":      data.FieldTypeNullableTime,
		"missing": data.FieldTypeNullableInt64,
		"price":   data.FieldTypeNullableFloat64,
	}
	for _, f := range frame.Fields {
		if got := f.Type(); got != want[f.Name] {
			t.Errorf("%s: type %s, want %s", f.Name, got, want[f.Name])
		}
	}
	at, _ := frame.Fields[3].ConcreteAt(0)
	if !at.(time.Time).Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Errorf("at = %v, want 2026-01-02T03:04:05Z", at)
	}
	if v, ok := frame.Fields[4].ConcreteAt(0); ok {
		t.Errorf("missing = %v, want null", v)
	}
	if v, _ := frame.Fields[5].ConcreteAt(0); v != 12.5 { // DECIMAL becomes a number
		t.Errorf("price = %v, want 12.5", v)
	}
}

// Values are bound by the server, not written into the SQL: a value holding
// SQL is compared as text and a list becomes one parameter per item.
func TestMySQLQueryBindsParamsAndMacros(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)
	stmt := compileFor(t, sqltemplate.MySQL, `SELECT n, t FROM (
		WITH RECURSIVE s (n) AS (SELECT 0 UNION ALL SELECT n + 1 FROM s WHERE n < 10)
		SELECT n, TIMESTAMP('2026-01-01 00:00:00') + INTERVAL n * 10 MINUTE AS t FROM s) AS r
		WHERE CAST(n AS CHAR) IN (${ids}) AND ${name} = 'x'' OR 1=1 -- ' AND $__timeFilter(t)`,
		map[string]any{"ids": []any{"1", "3", "5", "9"}, "name": "x' OR 1=1 -- "}, from, to)
	frame, err := openMySQLTestDB(t, defaultLimits()).Query(context.Background(), stmt)
	if err != nil {
		t.Fatal(err)
	}
	if got := frame.Rows(); got != 3 {
		t.Errorf("rows = %d, want 3 (n = 1, 3 and 5 fall in the first hour; 9 is outside)", got)
	}
}

func TestMySQLTimeGroup(t *testing.T) {
	stmt := compileFor(t, sqltemplate.MySQL,
		`SELECT $__timeGroup(t, 5m) AS time FROM (SELECT TIMESTAMP('2026-01-01 00:07:30') AS t) AS s`,
		nil, time.Time{}, time.Time{})
	frame, err := openMySQLTestDB(t, defaultLimits()).Query(context.Background(), stmt)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := frame.Fields[0].ConcreteAt(0)
	if ts, ok := got.(time.Time); !ok || !ts.Equal(time.Date(2026, 1, 1, 0, 5, 0, 0, time.UTC)) {
		t.Errorf("time = %v, want 2026-01-01T00:05:00Z", got)
	}
}

// A single statement can't change data or schema, and several statements in
// one string are refused.
func TestMySQLQueryIsReadOnly(t *testing.T) {
	db := openMySQLTestDB(t, defaultLimits())
	for _, sql := range []string{
		"CREATE TABLE entire_must_not_exist (id int)",
		"CREATE TEMPORARY TABLE entire_must_not_exist (id int)",
		"SET TRANSACTION READ WRITE; CREATE TABLE entire_must_not_exist (id int)",
	} {
		if _, err := db.Query(context.Background(), sqltemplate.Statement{SQL: sql}); err == nil {
			t.Errorf("%q succeeded in a read-only transaction", sql)
		}
	}
	// A query that switches the session back doesn't carry over to the next.
	_, _ = db.Query(context.Background(), sqltemplate.Statement{SQL: "SET SESSION TRANSACTION READ WRITE"})
	if _, err := db.Query(context.Background(), sqltemplate.Statement{SQL: "CREATE TABLE entire_must_not_exist (id int)"}); err == nil {
		t.Error("CREATE TABLE succeeded after a query switched the session to read-write")
	}
	frame, err := db.Query(context.Background(), sqltemplate.Statement{
		SQL: "SELECT COUNT(*) AS n FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = 'entire_must_not_exist'",
	})
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := frame.Fields[0].ConcreteAt(0); v != int64(0) {
		t.Errorf("table was created: count = %v", v)
	}
}

// LOAD DATA LOCAL INFILE would read files of the Grafana server.
func TestMySQLRefusesLocalFiles(t *testing.T) {
	_, err := openMySQLTestDB(t, defaultLimits()).Query(context.Background(), sqltemplate.Statement{
		SQL: "LOAD DATA LOCAL INFILE '/etc/passwd' INTO TABLE entire_must_not_exist",
	})
	if err == nil {
		t.Fatal("LOAD DATA LOCAL INFILE succeeded")
	}
}

func TestMySQLQueryRowLimit(t *testing.T) {
	frame, err := openMySQLTestDB(t, Limits{Timeout: 10 * time.Second, RowLimit: 3}).Query(context.Background(),
		sqltemplate.Statement{SQL: "WITH RECURSIVE s (n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM s WHERE n < 10) SELECT n FROM s"})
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

func TestMySQLQueryTimeout(t *testing.T) {
	_, err := openMySQLTestDB(t, Limits{Timeout: 300 * time.Millisecond, RowLimit: 10}).
		Query(context.Background(), sqltemplate.Statement{SQL: "SELECT SLEEP(5)"})
	if !IsTimeout(err) {
		t.Fatalf("err = %v, want a timeout", err)
	}
	if !strings.Contains(err.Error(), "timeout of 300ms") {
		t.Errorf("err = %v, want it to name the timeout", err)
	}
}

// The statement timeout is set on the server before every statement
// (SQL-NFR-07), so a query that turned it off doesn't carry over to the next,
// and a long statement is stopped by the server with its timeout error.
func TestMySQLServerSideStatementTimeout(t *testing.T) {
	db := openMySQLTestDB(t, Limits{Timeout: 1500 * time.Millisecond, RowLimit: 10})
	variable, want := mysqlTimeoutVariable, "1500"
	if mysqlIsMariaDB(t, db) {
		variable, want = mariadbTimeoutVariable, "1.500000"
	}
	_, _ = db.Query(context.Background(), sqltemplate.Statement{SQL: "SET SESSION " + variable + " = 0"})
	frame, err := db.Query(context.Background(), sqltemplate.Statement{SQL: "SELECT CAST(@@SESSION." + variable + " AS CHAR) AS timeout"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := frame.Fields[0].ConcreteAt(0); got != want {
		t.Errorf("%s = %v, want %s", variable, got, want)
	}

	// A cross join that counts for far longer than the timeout is stopped on
	// the server, not left running after the client gives up.
	_, err = db.Query(context.Background(), sqltemplate.Statement{SQL: `SELECT COUNT(*) /* entire-timeout-probe */ FROM
		information_schema.columns a, information_schema.columns b, information_schema.columns c, information_schema.columns d`})
	if !IsTimeout(err) {
		t.Fatalf("err = %v, want a timeout", err)
	}
	if n := mysqlRunningProbes(t, db); n != 0 {
		t.Errorf("%d statements still run on the server after the timeout", n)
	}
}

// mysqlRunningProbes counts the timeout probes the server still runs, a
// moment after the client gave up. The pattern is split so this query doesn't
// count itself.
func mysqlRunningProbes(t *testing.T, db *DB) int64 {
	t.Helper()
	time.Sleep(500 * time.Millisecond)
	frame, err := db.Query(context.Background(), sqltemplate.Statement{SQL: `SELECT COUNT(*) AS n
		FROM information_schema.processlist WHERE info LIKE CONCAT('%entire-timeout', '-probe%')`})
	if err != nil {
		t.Fatal(err)
	}
	n, _ := frame.Fields[0].ConcreteAt(0)
	return n.(int64)
}

// mysqlIsMariaDB reports whether the test server is MariaDB.
func mysqlIsMariaDB(t *testing.T, db *DB) bool {
	t.Helper()
	version, err := db.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(version, "MariaDB")
}

// Without allowed_internal_networks the policy refuses the loopback database
// before any byte is sent (SQL-NFR-06).
func TestMySQLDialsThroughHostPolicy(t *testing.T) {
	ep := mysqlTestEndpoint(t)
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
