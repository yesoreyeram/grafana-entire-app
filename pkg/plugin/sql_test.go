package plugin

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqlrun"
)

const sqlTestManifest = `{"schemaVersion":1,"kind":"sql","driver":"postgres","name":"demo",
	"connection":{"fields":[{"key":"schema","default":"public"},{"key":"tenant","type":"secret","placement":{"sql":true}},{"key":"region"}]},
	"queries":[{"id":"q","params":[{"key":"id"},{"key":"ids","type":"multiselect","options":["a","b"]}],
		"sql":"SELECT ${id}::text AS id, ${config.schema}::text AS schema FROM (SELECT now() - interval '1 minute' AS t) AS s WHERE $__timeFilter(t)"}]}`

func TestSQLValueResolvesParamsAndConnectionFields(t *testing.T) {
	m := mustManifest(t, sqlTestManifest)
	qt, _ := m.Query("q")
	v := vars{
		params:   map[string]any{"id": "7", "undeclared": "x"},
		settings: settingsWith(map[string]any{"region": "eu", "tenant": "plain"}, map[string]string{"tenant": "t-secret"}),
		used:     &models.UsedSet{},
		manifest: m,
	}
	lookup := v.sqlValue(qt)
	cases := []struct {
		name   string
		want   any
		wantOK bool
	}{
		{"id", "7", true},
		{"ids", nil, true},         // declared without a value binds NULL
		{"undeclared", nil, false}, // only declared params resolve
		{"config.tenant", "t-secret", true},
		{"config.region", "eu", true},
		{"config.schema", "public", true}, // the manifest's default
		{"config.missing", nil, true},
	}
	for _, c := range cases {
		got, ok, err := lookup(c.name)
		if err != nil || ok != c.wantOK || got != c.want {
			t.Errorf("%s = %v, %v, %v; want %v, %v", c.name, got, ok, err, c.want, c.wantOK)
		}
	}
}

func TestCompileSQLNamesTheQuery(t *testing.T) {
	m := mustManifest(t, sqlTestManifest)
	qt, _ := m.Query("q")
	qt.SQL = "SELECT '${id}'"
	_, err := compileSQL(m.Driver, qt, vars{params: map[string]any{}, settings: &models.PluginSettings{}}, time.Minute)
	if err == nil || !strings.HasPrefix(err.Error(), `query "q": ${id} is inside quotes`) {
		t.Fatalf("err = %v, want the quoted reference refused for query q", err)
	}
}

func TestDatabaseFailureStatus(t *testing.T) {
	settings := &models.PluginSettings{}
	settings.SetSecrets(map[string]string{"password": "pw-secret"})
	ds := &Datasource{settings: settings}
	cases := []struct {
		name   string
		err    error
		status backend.Status
	}{
		{"host policy", fmt.Errorf("dial: %w", netguard.ErrBlocked), backend.StatusForbidden},
		{"timeout", &sqlrun.TimeoutError{Limit: "1s", Err: context.DeadlineExceeded}, backend.StatusTimeout},
		{"database error", errors.New("relation does not exist; password pw-secret"), backend.StatusBadGateway},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := ds.databaseFailure(c.err)
			if res.Status != c.status {
				t.Errorf("status = %v, want %v", res.Status, c.status)
			}
			if strings.Contains(res.Error.Error(), "pw-secret") {
				t.Errorf("error leaks the password: %v", res.Error)
			}
		})
	}
}

func TestMergeMetaKeepsNotices(t *testing.T) {
	frame := data.NewFrame("q")
	frame.SetMeta(&data.FrameMeta{Notices: []data.Notice{{Severity: data.NoticeSeverityWarning, Text: "limited"}}})
	mergeMeta(frame, sqlMeta(origin{manifest: "demo"}, "SELECT $1"))
	if frame.Meta.ExecutedQueryString != "SELECT $1" || len(frame.Meta.Notices) != 1 {
		t.Errorf("meta = %+v, want the statement and the row limit notice", frame.Meta)
	}
}

// The pool is reused while the driver stays the same and closed by Dispose.
func TestSQLPoolLifecycle(t *testing.T) {
	ds := newDS(t, "", map[string]any{"host": "db.example.com", "database": "shop", "username": "reader"}, nil)
	m := mustManifest(t, sqlTestManifest)
	first, err := ds.sqlDB(m)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := ds.sqlDB(m)
	if first != again {
		t.Error("a second query opened a new pool")
	}
	ds.Dispose()
	if ds.sql.db != nil {
		t.Error("Dispose kept the pool")
	}
}

// End to end against PostgreSQL (SQL-NFR-05); see pkg/sqlrun for the variables.
func postgresDS(t *testing.T, extra map[string]any) *Datasource {
	t.Helper()
	return databaseDS(t, "ENTIRE_TEST_POSTGRES_", 5432, sqlTestManifest, extra)
}

// databaseDS is a datasource for the test database named by the environment
// variables with the given prefix (HOST, PORT, DATABASE, USER, PASSWORD).
func databaseDS(t *testing.T, env string, port int, manifestJSON string, extra map[string]any) *Datasource {
	t.Helper()
	host := os.Getenv(env + "HOST")
	if host == "" {
		t.Skip(env + "HOST is not set")
	}
	if p := os.Getenv(env + "PORT"); p != "" {
		_, _ = fmt.Sscanf(p, "%d", &port)
	}
	if ips, err := net.LookupIP(host); err != nil || len(ips) == 0 || !ips[0].IsLoopback() {
		t.Skip("the end-to-end datasource tests need the test database on loopback")
	}
	jsonData := map[string]any{
		"host": host, "port": port, "tlsMode": "disable",
		"database": os.Getenv(env + "DATABASE"), "username": os.Getenv(env + "USER"),
	}
	for k, v := range extra {
		jsonData[k] = v
	}
	ds := newDS(t, "", jsonData, map[string]string{"password": os.Getenv(env + "PASSWORD")})
	ds.source = staticSource{mustManifest(t, manifestJSON)}
	t.Cleanup(ds.Dispose)
	return ds
}

func TestPostgresSaveAndTest(t *testing.T) {
	ds := postgresDS(t, nil)
	res, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != backend.HealthStatusOk || !strings.HasPrefix(res.Message, "Connected to postgres ") {
		t.Fatalf("health = %+v, want connected with the server version", res)
	}
}

func TestPostgresQueryData(t *testing.T) {
	ds := postgresDS(t, nil)
	res := run(t, ds, `{"queryId":"q","params":{"id":"x' OR '1'='1"}}`)
	if res.Error != nil {
		t.Fatal(res.Error)
	}
	frame := res.Frames[0]
	if frame.Name != "q" || frame.RefID != "A" || frame.Rows() != 1 {
		t.Fatalf("frame %s/%s with %d rows, want q/A with 1 row", frame.Name, frame.RefID, frame.Rows())
	}
	if id, _ := frame.Fields[0].ConcreteAt(0); id != "x' OR '1'='1" {
		t.Errorf("id = %v, want the param bound as text", id)
	}
	if schema, _ := frame.Fields[1].ConcreteAt(0); schema != "public" {
		t.Errorf("schema = %v, want the connection field default", schema)
	}
	want := "SELECT $1::text AS id, $2::text AS schema FROM (SELECT now() - interval '1 minute' AS t) AS s WHERE t BETWEEN $3 AND $4"
	if got := frame.Meta.ExecutedQueryString; got != want {
		t.Errorf("executed query = %q, want %q", got, want)
	}
	if frame.Meta.Custom.(map[string]any)["manifest"] != "demo" {
		t.Errorf("custom meta = %v, want the manifest name", frame.Meta.Custom)
	}
}

func TestPostgresQueryErrorsAreDownstream(t *testing.T) {
	ds := postgresDS(t, map[string]any{"timeout": 1})
	ds.source = staticSource{mustManifest(t, `{"schemaVersion":1,"kind":"sql","driver":"postgres","name":"demo",
		"queries":[{"id":"bad","sql":"SELECT * FROM entire_missing_table"},{"id":"slow","sql":"SELECT pg_sleep(3)"}]}`)}
	bad := run(t, ds, `{"queryId":"bad"}`)
	if bad.Status != backend.StatusBadGateway || bad.ErrorSource != backend.ErrorSourceDownstream {
		t.Errorf("missing table: status %v source %v, want bad gateway downstream", bad.Status, bad.ErrorSource)
	}
	slow := run(t, ds, `{"queryId":"slow"}`)
	if slow.Status != backend.StatusTimeout || !strings.Contains(slow.Error.Error(), "timeout of 1s") {
		t.Errorf("slow query: status %v err %v, want a 1s timeout", slow.Status, slow.Error)
	}
}

const mysqlTestManifest = `{"schemaVersion":1,"kind":"sql","driver":"mysql","name":"shop",
	"connection":{"fields":[{"key":"region","default":"eu"}]},
	"queries":[
		{"id":"q","params":[{"key":"id"}],
			"sql":"SELECT CAST(${id} AS CHAR) AS id, CAST(${config.region} AS CHAR) AS region FROM (SELECT NOW() - INTERVAL 1 MINUTE AS t) AS s WHERE $__timeFilter(t)"},
		{"id":"series","format":"time_series",
			"sql":"SELECT TIMESTAMP('2026-01-01 00:00:00') AS time, 'a' AS host, CAST(1.5 AS DECIMAL(4,1)) AS cpu UNION ALL SELECT TIMESTAMP('2026-01-01 00:00:00'), 'b', 2.5"},
		{"id":"slow","sql":"SELECT SLEEP(3)"}]}`

// End to end against MySQL (SQL-NFR-05); see pkg/sqlrun for the variables.
func TestMySQLSaveAndQuery(t *testing.T) {
	ds := databaseDS(t, "ENTIRE_TEST_MYSQL_", 3306, mysqlTestManifest, map[string]any{"timeout": 1})
	health, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if health.Status != backend.HealthStatusOk || !strings.HasPrefix(health.Message, "Connected to mysql ") {
		t.Fatalf("health = %+v, want connected with the server version", health)
	}

	res := run(t, ds, `{"queryId":"q","params":{"id":"x' OR '1'='1"}}`)
	if res.Error != nil {
		t.Fatal(res.Error)
	}
	frame := res.Frames[0]
	if id, _ := frame.Fields[0].ConcreteAt(0); id != "x' OR '1'='1" {
		t.Errorf("id = %v, want the param bound as text", id)
	}
	if region, _ := frame.Fields[1].ConcreteAt(0); region != "eu" {
		t.Errorf("region = %v, want the connection field default", region)
	}
	want := "SELECT CAST(? AS CHAR) AS id, CAST(? AS CHAR) AS region FROM (SELECT NOW() - INTERVAL 1 MINUTE AS t) AS s WHERE t BETWEEN ? AND ?"
	if got := frame.Meta.ExecutedQueryString; got != want {
		t.Errorf("executed query = %q, want %q", got, want)
	}

	series := run(t, ds, `{"queryId":"series"}`)
	if series.Error != nil {
		t.Fatal(series.Error)
	}
	if got := len(series.Frames[0].Fields); got != 3 {
		t.Errorf("time series has %d fields, want time and one cpu series per host", got)
	}

	slow := run(t, ds, `{"queryId":"slow"}`)
	if slow.Status != backend.StatusTimeout || slow.ErrorSource != backend.ErrorSourceDownstream {
		t.Errorf("slow query: status %v source %v, want a downstream timeout", slow.Status, slow.ErrorSource)
	}
}

const mssqlTestManifest = `{"schemaVersion":1,"kind":"sql","driver":"mssql","name":"erp",
	"connection":{"fields":[{"key":"region","default":"eu"}]},
	"queries":[
		{"id":"q","params":[{"key":"id"}],
			"sql":"SELECT CAST(${id} AS nvarchar(50)) AS id, CAST(${config.region} AS nvarchar(10)) AS region FROM (SELECT DATEADD(minute, -1, SYSUTCDATETIME()) AS t) AS s WHERE $__timeFilter(t)"},
		{"id":"series","format":"time_series",
			"sql":"SELECT CAST('2026-01-01T00:00:00' AS datetime2) AS time, 'a' AS host, CAST(1.5 AS decimal(4,1)) AS cpu UNION ALL SELECT CAST('2026-01-01T00:00:00' AS datetime2), 'b', 2.5"},
		{"id":"slow","sql":"WAITFOR DELAY '00:00:03'; SELECT 1 AS n"}]}`

// End to end against SQL Server (SQL-NFR-05); see pkg/sqlrun for the variables.
func TestMSSQLSaveAndQuery(t *testing.T) {
	ds := databaseDS(t, "ENTIRE_TEST_MSSQL_", 1433, mssqlTestManifest, map[string]any{"timeout": 1})
	health, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if health.Status != backend.HealthStatusOk || !strings.HasPrefix(health.Message, "Connected to mssql ") {
		t.Fatalf("health = %+v, want connected with the server version", health)
	}

	res := run(t, ds, `{"queryId":"q","params":{"id":"x' OR '1'='1"}}`)
	if res.Error != nil {
		t.Fatal(res.Error)
	}
	frame := res.Frames[0]
	if id, _ := frame.Fields[0].ConcreteAt(0); id != "x' OR '1'='1" {
		t.Errorf("id = %v, want the param bound as text", id)
	}
	if region, _ := frame.Fields[1].ConcreteAt(0); region != "eu" {
		t.Errorf("region = %v, want the connection field default", region)
	}
	want := "SELECT CAST(@p1 AS nvarchar(50)) AS id, CAST(@p2 AS nvarchar(10)) AS region FROM (SELECT DATEADD(minute, -1, SYSUTCDATETIME()) AS t) AS s WHERE t BETWEEN @p3 AND @p4"
	if got := frame.Meta.ExecutedQueryString; got != want {
		t.Errorf("executed query = %q, want %q", got, want)
	}

	series := run(t, ds, `{"queryId":"series"}`)
	if series.Error != nil {
		t.Fatal(series.Error)
	}
	if got := len(series.Frames[0].Fields); got != 3 {
		t.Errorf("time series has %d fields, want time and one cpu series per host", got)
	}

	slow := run(t, ds, `{"queryId":"slow"}`)
	if slow.Status != backend.StatusTimeout || slow.ErrorSource != backend.ErrorSourceDownstream {
		t.Errorf("slow query: status %v source %v, want a downstream timeout", slow.Status, slow.ErrorSource)
	}
}

const clickhouseTestManifest = `{"schemaVersion":1,"kind":"sql","driver":"clickhouse","name":"events",
	"connection":{"fields":[{"key":"region","default":"eu"}]},
	"queries":[
		{"id":"q","params":[{"key":"id"}],
			"sql":"SELECT toString(${id}) AS id, toString(${config.region}) AS region FROM (SELECT now() - 60 AS t) WHERE $__timeFilter(t)"},
		{"id":"series","format":"time_series",
			"sql":"SELECT toDateTime('2026-01-01 00:00:00', 'UTC') AS time, host, toDecimal32(cpu, 1) AS cpu FROM values('host String, cpu Float64', ('a', 1.5), ('b', 2.5))"},
		{"id":"write","sql":"CREATE TABLE entire_must_not_exist (id Int32) ENGINE = Memory"},
		{"id":"slow","sql":"SELECT count() FROM numbers_mt(1000000000000)"}]}`

// End to end against ClickHouse (SQL-NFR-05); see pkg/sqlrun for the variables.
func TestClickHouseSaveAndQuery(t *testing.T) {
	ds := databaseDS(t, "ENTIRE_TEST_CLICKHOUSE_", 9000, clickhouseTestManifest, map[string]any{"timeout": 1})
	health, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if health.Status != backend.HealthStatusOk || !strings.HasPrefix(health.Message, "Connected to clickhouse ") {
		t.Fatalf("health = %+v, want connected with the server version", health)
	}

	res := run(t, ds, `{"queryId":"q","params":{"id":"x' OR '1'='1"}}`)
	if res.Error != nil {
		t.Fatal(res.Error)
	}
	frame := res.Frames[0]
	if id, _ := frame.Fields[0].ConcreteAt(0); id != "x' OR '1'='1" {
		t.Errorf("id = %v, want the param bound as text", id)
	}
	if region, _ := frame.Fields[1].ConcreteAt(0); region != "eu" {
		t.Errorf("region = %v, want the connection field default", region)
	}
	want := "SELECT toString(?) AS id, toString(?) AS region FROM (SELECT now() - 60 AS t) WHERE t BETWEEN ? AND ?"
	if got := frame.Meta.ExecutedQueryString; got != want {
		t.Errorf("executed query = %q, want %q", got, want)
	}

	series := run(t, ds, `{"queryId":"series"}`)
	if series.Error != nil {
		t.Fatal(series.Error)
	}
	if got := len(series.Frames[0].Fields); got != 3 {
		t.Errorf("time series has %d fields, want time and one cpu series per host", got)
	}

	if write := run(t, ds, `{"queryId":"write"}`); write.Error == nil || write.ErrorSource != backend.ErrorSourceDownstream {
		t.Errorf("write: error %v source %v, want a downstream readonly refusal", write.Error, write.ErrorSource)
	}

	slow := run(t, ds, `{"queryId":"slow"}`)
	if slow.Status != backend.StatusTimeout || slow.ErrorSource != backend.ErrorSourceDownstream {
		t.Errorf("slow query: status %v source %v, want a downstream timeout", slow.Status, slow.ErrorSource)
	}
}

func TestShapeResult(t *testing.T) {
	long := func() *data.Frame {
		return data.NewFrame("q",
			data.NewField("time", nil, []time.Time{time.Unix(60, 0), time.Unix(0, 0)}),
			data.NewField("host", nil, []string{"a", "b"}),
			data.NewField("v", nil, []float64{1, 2}))
	}
	cases := []struct {
		name       string
		format     string
		frame      *data.Frame
		wantFields int
		wantErr    error
	}{
		{"table is the default", "", long(), 3, nil},
		{"table keeps long rows", "table", long(), 3, nil},
		{"time_series widens long rows", "time_series", long(), 3, nil},
		{"time_series without a time column", "time_series", data.NewFrame("q", data.NewField("v", nil, []float64{1})), 0, sqlrun.ErrNoTimeColumn},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := shapeResult(c.frame, &manifest.QueryType{ID: "q", Format: c.format})
			if !errors.Is(err, c.wantErr) {
				t.Fatalf("err = %v, want %v", err, c.wantErr)
			}
			if err != nil {
				return
			}
			if len(got.Fields) != c.wantFields {
				t.Errorf("%d fields, want %d", len(got.Fields), c.wantFields)
			}
			wide := got.Meta != nil && got.Meta.Type == data.FrameTypeTimeSeriesWide
			if wide != (c.format == "time_series") {
				t.Errorf("meta = %+v, want a wide time series only for time_series", got.Meta)
			}
		})
	}
}

func TestMergeMetaKeepsTheFrameType(t *testing.T) {
	frame := data.NewFrame("q")
	frame.SetMeta(&data.FrameMeta{Type: data.FrameTypeTimeSeriesWide, TypeVersion: data.FrameTypeVersion{0, 1}})
	mergeMeta(frame, sqlMeta(origin{manifest: "demo"}, "SELECT 1"))
	if frame.Meta.Type != data.FrameTypeTimeSeriesWide || frame.Meta.TypeVersion != (data.FrameTypeVersion{0, 1}) {
		t.Errorf("meta = %+v, want the wide time series type kept", frame.Meta)
	}
}

func TestPostgresTimeSeriesFormat(t *testing.T) {
	ds := postgresDS(t, nil)
	ds.source = staticSource{mustManifest(t, `{"schemaVersion":1,"kind":"sql","driver":"postgres","name":"demo",
		"queries":[
			{"id":"series","format":"time_series","sql":"SELECT t, host, v FROM (VALUES (to_timestamp(60), 'a', 2.0), (to_timestamp(0), 'a', 1.0), (to_timestamp(0), 'b', 3.0)) AS s(t, host, v)"},
			{"id":"notime","format":"time_series","sql":"SELECT 1 AS v"}]}`)}
	res := run(t, ds, `{"queryId":"series"}`)
	if res.Error != nil {
		t.Fatal(res.Error)
	}
	frame := res.Frames[0]
	if frame.RefID != "A" || frame.Meta.Type != data.FrameTypeTimeSeriesWide || len(frame.Fields) != 3 || frame.Rows() != 2 {
		t.Fatalf("frame %s type %s with %d fields and %d rows, want a wide frame A with a and b over 2 times", frame.RefID, frame.Meta.Type, len(frame.Fields), frame.Rows())
	}
	if frame.Fields[2].Labels["host"] != "b" {
		t.Errorf("labels = %v, want host b on the last field", frame.Fields[2].Labels)
	}
	if v, ok := frame.Fields[2].ConcreteAt(1); ok {
		t.Errorf("b at the second time = %v, want null", v)
	}
	notime := run(t, ds, `{"queryId":"notime"}`)
	if notime.Status != backend.StatusBadRequest || !strings.Contains(notime.Error.Error(), "needs a time column") {
		t.Errorf("no time column: status %v err %v, want a bad request naming the time column", notime.Status, notime.Error)
	}
}

const postgresEchoManifest = `{"schemaVersion":1,"kind":"sql","driver":"postgres","name":"demo",
	"connection":{"fields":[{"key":"tenant","type":"secret","placement":{"sql":true}}]},
	"queries":[
		{"id":"table","sql":"SELECT 'tenant ' || ${config.tenant}::text AS echoed"},
		{"id":"series","format":"time_series","sql":"SELECT now() AS time, ${config.tenant}::text AS tenant, 1.5::float8 AS v"}]}`

// End to end against PostgreSQL: a statement that selects a secret
// connection field returns it redacted, in values and in series labels
// (AUTH-NFR-07).
func TestPostgresFramesHideSecrets(t *testing.T) {
	const tenant = "tenant-secret-42"
	ds := databaseDS(t, "ENTIRE_TEST_POSTGRES_", 5432, postgresEchoManifest, nil)
	ds.settings.SetSecrets(map[string]string{"password": os.Getenv("ENTIRE_TEST_POSTGRES_PASSWORD"), "config.tenant": tenant})

	table := run(t, ds, `{"queryId":"table"}`)
	if table.Error != nil {
		t.Fatal(table.Error)
	}
	if got, _ := table.Frames[0].Fields[0].ConcreteAt(0); got != "tenant ***" {
		t.Errorf("echoed = %v, want the secret redacted", got)
	}

	series := run(t, ds, `{"queryId":"series"}`)
	if series.Error != nil {
		t.Fatal(series.Error)
	}
	redacted := false
	for _, f := range series.Frames[0].Fields {
		if strings.Contains(f.Name, tenant) || strings.Contains(f.Labels.String(), tenant) {
			t.Errorf("field %q with labels %v carries the secret", f.Name, f.Labels)
		}
		redacted = redacted || f.Labels["tenant"] == masked
	}
	if !redacted {
		t.Errorf("fields %v: want a series labelled tenant=%s", series.Frames[0].Fields, masked)
	}
}

const postgresNumberManifest = `{"schemaVersion":1,"kind":"sql","driver":"postgres","name":"demo",
	"connection":{"fields":[{"key":"pin","type":"secret","placement":{"sql":true}}]},
	"queries":[
		{"id":"numbers","sql":"SELECT CAST(${config.pin}::text AS bigint) AS whole, CAST('9' || ${config.pin}::text AS numeric) AS part, 5::bigint AS other, 1.5::numeric AS decimal, NULL::numeric AS none"},
		{"id":"series","format":"time_series","sql":"SELECT now() AS time, CAST(${config.pin}::text AS bigint) AS v"}]}`

// End to end against PostgreSQL: a digit-only secret selected as a number
// reaches no cell, also where a float64 would round it to another number
// (AUTH-NFR-08, AUTH-SEC-03).
func TestPostgresFramesHideNumericSecrets(t *testing.T) {
	const pin = "9007199254740993"
	ds := databaseDS(t, "ENTIRE_TEST_POSTGRES_", 5432, postgresNumberManifest, nil)
	ds.settings.SetSecrets(map[string]string{"password": os.Getenv("ENTIRE_TEST_POSTGRES_PASSWORD"), "config.pin": pin})

	res := run(t, ds, `{"queryId":"numbers"}`)
	if res.Error != nil {
		t.Fatal(res.Error)
	}
	want := map[string]string{"whole": `[null]`, "part": `[null]`, "other": `[5]`, "decimal": `[1.5]`, "none": `[null]`}
	for _, f := range res.Frames[0].Fields {
		if got := columnJSON(t, f); want[f.Name] != "" && got != want[f.Name] {
			t.Errorf("%s = %s, want %s", f.Name, got, want[f.Name])
		}
	}
	if !hasNumberNotice(res.Frames[0]) {
		t.Error("want a notice about the withheld numbers")
	}

	series := run(t, ds, `{"queryId":"series"}`)
	if series.Error != nil {
		t.Fatal(series.Error)
	}
	if got := columnJSON(t, series.Frames[0].Fields[1]); got != `[null]` {
		t.Errorf("series = %s, want the value withheld", got)
	}
}
