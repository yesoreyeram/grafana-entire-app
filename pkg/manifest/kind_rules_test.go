package manifest

import (
	"slices"
	"testing"

	"github.com/yesoreyeram/grafana-entire-app/pkg/sqltemplate"
)

// Every driver a manifest may declare has a SQL dialect, and every dialect can
// be declared (SQL-FR-01).
func TestDriversMatchSQLDialects(t *testing.T) {
	got := slices.Sorted(slices.Values(drivers))
	want := slices.Sorted(slices.Values(sqltemplate.Drivers()))
	if !slices.Equal(got, want) {
		t.Fatalf("manifest drivers %v, sqltemplate dialects %v", got, want)
	}
}

func TestParseSQLManifest(t *testing.T) {
	m, err := Parse(`{"schemaVersion":1,"kind":"sql","driver":"mysql","name":"m",
		"queries":[{"id":"a","params":[{"key":"host"}],"sql":"SELECT * FROM t WHERE host = ${host}"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if m.Driver != DriverMySQL || m.Queries[0].SQL == "" || m.Queries[0].Request != nil {
		t.Fatalf("decoded %+v", m)
	}
}

func TestHTTPRequestDefaultsToBaseURL(t *testing.T) {
	q := QueryType{ID: "a"}
	if r := q.HTTPRequest(); r == nil || r.Path != "" || r.MethodOrDefault() != "GET" {
		t.Fatalf("HTTPRequest() = %+v, want an empty GET", r)
	}
	want := &Request{Path: "/x"}
	q.Request = want
	if q.HTTPRequest() != want {
		t.Fatal("HTTPRequest() did not return the declared request")
	}
}
