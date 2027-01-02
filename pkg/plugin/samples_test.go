package plugin

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

// sqlSamples are the sample manifests of each driver (SQL-FR-09), with the
// environment prefix and standard port of the test database that runs them.
var sqlSamples = []struct {
	driver, env string
	port        int
}{
	{manifest.DriverPostgres, "ENTIRE_TEST_POSTGRES_", 5432},
	{manifest.DriverMySQL, "ENTIRE_TEST_MYSQL_", 3306},
	{manifest.DriverMSSQL, "ENTIRE_TEST_MSSQL_", 1433},
	{manifest.DriverClickHouse, "ENTIRE_TEST_CLICKHOUSE_", 9000},
}

// sampleHosts are the series the samples' "series" query generates.
var sampleHosts = []string{"web-1", "web-2", "db-1"}

func readSample(t *testing.T, driver string) (string, *manifest.Manifest) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "src", "samples", driver+"-sample.manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := mustManifest(t, string(raw))
	if m.Kind != manifest.KindSQL || m.Driver != driver {
		t.Fatalf("sample %s is %s/%s, want sql/%s", m.Name, m.Kind, m.Driver, driver)
	}
	return string(raw), m
}

// defaultParams are a query's param defaults, as a query that sets none gets.
func defaultParams(qt *manifest.QueryType) map[string]any {
	params := map[string]any{}
	for _, p := range qt.Params {
		if p.Default != nil {
			params[p.Key] = p.Default
		}
	}
	return params
}

// Every sample statement compiles for its driver with the default params and
// binds every value, so a sample can't ship a template the runtime refuses.
func TestSQLSamplesCompile(t *testing.T) {
	to := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	for _, s := range sqlSamples {
		t.Run(s.driver, func(t *testing.T) {
			_, m := readSample(t, s.driver)
			if len(m.Queries) == 0 {
				t.Fatal("sample has no queries")
			}
			for i := range m.Queries {
				qt := &m.Queries[i]
				v := vars{params: defaultParams(qt), settings: newDS(t, "", map[string]any{}, nil).settings,
					manifest: m, used: &models.UsedSet{}, from: to.Add(-6 * time.Hour), to: to}
				stmt, err := compileSQL(m.Driver, qt, v, time.Minute)
				if err != nil {
					t.Fatalf("query %s: %v", qt.ID, err)
				}
				if len(stmt.Args) == 0 && len(qt.Params) > 0 {
					t.Errorf("query %s binds no values", qt.ID)
				}
			}
		})
	}
}

// End to end against each test database (SQL-FR-09, SQL-NFR-05): Save & test
// passes and every sample query returns rows with its default params, the
// way a dashboard runs it (a time range and an interval).
func TestSQLSamplesRunAgainstDatabases(t *testing.T) {
	for _, s := range sqlSamples {
		t.Run(s.driver, func(t *testing.T) {
			raw, m := readSample(t, s.driver)
			ds := databaseDS(t, s.env, s.port, raw, nil)
			health, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
			if err != nil || health.Status != backend.HealthStatusOk {
				t.Fatalf("health = %+v, %v; want ok", health, err)
			}
			for _, qt := range m.Queries {
				t.Run(qt.ID, func(t *testing.T) {
					res := runSampleQuery(t, ds, qt.ID)
					if res.Error != nil {
						t.Fatal(res.Error)
					}
					if len(res.Frames) != 1 || res.Frames[0].Rows() == 0 {
						t.Fatalf("got %d frames, want one with rows", len(res.Frames))
					}
					if qt.ResultFormat() == manifest.FormatTimeSeries {
						checkSampleSeries(t, res.Frames[0])
					}
				})
			}
		})
	}
}

func runSampleQuery(t *testing.T, ds *Datasource, queryID string) backend.DataResponse {
	t.Helper()
	to := time.Now().UTC()
	resp, err := ds.QueryData(context.Background(), &backend.QueryDataRequest{Queries: []backend.DataQuery{{
		RefID: "A", JSON: []byte(`{"queryId":"` + queryID + `"}`), Interval: time.Minute,
		TimeRange: backend.TimeRange{From: to.Add(-6 * time.Hour), To: to},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return resp.Responses["A"]
}

// checkSampleSeries expects a wide frame: a time field and one value field
// per generated host, labelled with it.
func checkSampleSeries(t *testing.T, frame *data.Frame) {
	t.Helper()
	if frame.TimeSeriesSchema().Type != data.TimeSeriesTypeWide {
		t.Fatalf("frame is %s, want a wide time series", frame.TimeSeriesSchema().Type)
	}
	hosts := map[string]bool{}
	for _, f := range frame.Fields[1:] {
		hosts[f.Labels["host"]] = true
	}
	for _, h := range sampleHosts {
		if !hosts[h] {
			t.Errorf("no series for host %s; labels %v", h, hosts)
		}
	}
}
