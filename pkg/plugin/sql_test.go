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
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqlrun"
)

const sqlTestManifest = `{"schemaVersion":1,"kind":"sql","driver":"postgres","name":"demo",
	"connection":{"fields":[{"key":"schema","default":"public"},{"key":"tenant","type":"secret"},{"key":"region"}]},
	"queries":[{"id":"q","params":[{"key":"id"},{"key":"ids","type":"multiselect","options":["a","b"]}],
		"sql":"SELECT ${id}::text AS id, ${config.schema}::text AS schema FROM (SELECT now() - interval '1 minute' AS t) AS s WHERE $__timeFilter(t)"}]}`

func TestSQLValueResolvesParamsAndConnectionFields(t *testing.T) {
	m := mustManifest(t, sqlTestManifest)
	qt, _ := m.Query("q")
	v := vars{
		params:   map[string]any{"id": "7", "undeclared": "x"},
		settings: &models.PluginSettings{Config: map[string]any{"region": "eu", "tenant": "plain"}, SecretConfig: map[string]string{"tenant": "t-secret"}},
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
		got, ok := lookup(c.name)
		if ok != c.wantOK || got != c.want {
			t.Errorf("%s = %v, %v; want %v, %v", c.name, got, ok, c.want, c.wantOK)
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
	ds := &Datasource{settings: &models.PluginSettings{Password: "pw-secret"}}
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
	mergeMeta(frame, sqlMeta("demo", false, "SELECT $1"))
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
	host := os.Getenv("ENTIRE_TEST_POSTGRES_HOST")
	if host == "" {
		t.Skip("ENTIRE_TEST_POSTGRES_HOST is not set")
	}
	port := 5432
	if p := os.Getenv("ENTIRE_TEST_POSTGRES_PORT"); p != "" {
		_, _ = fmt.Sscanf(p, "%d", &port)
	}
	if ips, err := net.LookupIP(host); err != nil || len(ips) == 0 || !ips[0].IsLoopback() {
		t.Skip("the end-to-end datasource tests need the test database on loopback")
	}
	jsonData := map[string]any{
		"host": host, "port": port, "tlsMode": "disable",
		"database": os.Getenv("ENTIRE_TEST_POSTGRES_DATABASE"), "username": os.Getenv("ENTIRE_TEST_POSTGRES_USER"),
	}
	for k, v := range extra {
		jsonData[k] = v
	}
	ds := newDS(t, "", jsonData, map[string]string{"password": os.Getenv("ENTIRE_TEST_POSTGRES_PASSWORD")})
	ds.source = staticSource{mustManifest(t, sqlTestManifest)}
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
