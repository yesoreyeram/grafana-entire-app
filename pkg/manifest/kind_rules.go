package manifest

import (
	"errors"
	"fmt"
	"slices"
)

// SQL drivers a sql manifest can declare (SQL-FR-01).
const (
	DriverPostgres   = "postgres"
	DriverMySQL      = "mysql"
	DriverMSSQL      = "mssql"
	DriverClickHouse = "clickhouse"
)

var drivers = []string{DriverPostgres, DriverMySQL, DriverMSSQL, DriverClickHouse}

const driverChoices = "postgres, mysql, mssql or clickhouse"

// validateKind checks that the manifest only uses the parts of the format its
// kind runs: an http manifest calls an API with requests, a sql manifest runs
// statements against a driver (MAN-FR-15, SQL-FR-01).
func (m *Manifest) validateKind() error {
	if m.Kind == KindSQL {
		return m.validateSQLShape()
	}
	return m.validateHTTPShape()
}

func (m *Manifest) validateHTTPShape() error {
	if m.Driver != "" {
		return errors.New("driver is only used by sql manifests: remove it or set kind to sql")
	}
	for i := range m.Queries {
		q := &m.Queries[i]
		if q.SQL != "" {
			return fmt.Errorf("query %s: sql is only used by sql manifests: describe the call in request", quote(q.ID))
		}
		if q.Format != "" {
			return fmt.Errorf("query %s: format is only used by sql manifests: remove it and shape the result in frame", quote(q.ID))
		}
	}
	return nil
}

func (m *Manifest) validateSQLShape() error {
	if err := m.validateDriver(); err != nil {
		return err
	}
	if err := m.rejectHTTPParts(); err != nil {
		return err
	}
	for i := range m.Queries {
		q := &m.Queries[i]
		if q.Request != nil {
			return fmt.Errorf("query %s: request is only used by http manifests: write the statement in sql", quote(q.ID))
		}
		if q.Frame.declared() {
			return fmt.Errorf("query %s: frame is only used by http manifests: a sql query's fields come from its columns", quote(q.ID))
		}
		if isBlank(q.SQL) {
			return fmt.Errorf("query %s needs sql: the statement it runs", quote(q.ID))
		}
	}
	return nil
}

func (m *Manifest) validateDriver() error {
	if m.Driver == "" {
		return fmt.Errorf("driver is required when kind is sql: use %s", driverChoices)
	}
	if !slices.Contains(drivers, m.Driver) {
		return fmt.Errorf("driver must be %s, not %s", driverChoices, quote(m.Driver))
	}
	return nil
}

// rejectHTTPParts refuses url, auth and health in a sql manifest: a database
// connection has its own address and credentials (SQL-FR-02) and its own health
// check (SQL-FR-07). An empty auth object counts as absent.
func (m *Manifest) rejectHTTPParts() error {
	parts := []struct {
		name    string
		present bool
	}{
		{"url", m.URL != nil},
		{"auth", len(m.Auth.Types) > 0 || m.Auth.APIKey.In != "" || m.Auth.APIKey.Name != ""},
		{"health", m.Health != nil},
	}
	for _, p := range parts {
		if p.present {
			return fmt.Errorf("%s is only used by http manifests: remove it from this sql manifest", p.name)
		}
	}
	return nil
}

// declared reports whether the frame maps anything. A sql query takes its
// fields from the column metadata, so a frame there would be silently ignored
// (SQL-FR-12); an empty frame object counts as absent.
func (f *Frame) declared() bool {
	return f.Rows != "" || len(f.Fields) > 0
}
