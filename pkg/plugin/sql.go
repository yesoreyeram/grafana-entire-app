package plugin

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqlconn"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqlrun"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqltemplate"
)

// sqlDialTimeout bounds one TCP dial to a database address.
const sqlDialTimeout = 10 * time.Second

// sqlPool holds a sql connection's pool (SQL-NFR-03). It is opened on first
// use for the driver of the published manifest and reopened if a later
// revision changes the driver; Dispose closes it for good when the settings
// change or the plugin stops.
type sqlPool struct {
	mu     sync.Mutex
	driver string
	db     *sqlrun.DB
	closed bool // set by Dispose; no pool is opened afterwards
}

// sqlOptions are the connection's limits (SQL-NFR-02) and its dialer, which
// applies the host policy to every database address (SQL-NFR-06).
func sqlOptions(s *models.PluginSettings, timeout time.Duration, policy *netguard.Policy) (sqlrun.Options, error) {
	rowLimit, err := s.RowLimit()
	if err != nil {
		return sqlrun.Options{}, err
	}
	dialer := netguard.NewDialer(policy, net.DefaultResolver, (&net.Dialer{Timeout: sqlDialTimeout, KeepAlive: 30 * time.Second}).DialContext)
	return sqlrun.Options{Limits: sqlrun.Limits{Timeout: timeout, RowLimit: rowLimit}, Dial: dialer.DialContext}, nil
}

// sqlDB returns the pool for the manifest's driver, opening it if needed.
func (d *Datasource) sqlDB(m *manifest.Manifest) (*sqlrun.DB, error) {
	d.sql.mu.Lock()
	defer d.sql.mu.Unlock()
	if d.sql.closed {
		return nil, errConnectionClosed
	}
	if d.sql.db != nil && d.sql.driver == m.Driver {
		return d.sql.db, nil
	}
	endpoint, err := sqlconn.FromSettings(m.Driver, d.settings)
	if err != nil {
		return nil, fmt.Errorf("invalid connection settings: %w", err)
	}
	db, err := sqlrun.Open(endpoint, d.sqlOptions)
	if err != nil {
		return nil, err
	}
	d.closeSQL()
	d.sql.driver, d.sql.db = m.Driver, db
	return db, nil
}

// closeSQL closes the pool; the caller holds d.sql.mu or owns d.
func (d *Datasource) closeSQL() {
	if d.sql.db != nil {
		_ = d.sql.db.Close()
		d.sql.db = nil
	}
}

// sqlQuery compiles a sql query's statement for the driver with bound
// parameters and time macros (SQL-FR-03, SQL-FR-05) and runs it (SQL-FR-06).
func (d *Datasource) sqlQuery(ctx context.Context, q backend.DataQuery, m *manifest.Manifest, qt *manifest.QueryType, v vars, draft bool) backend.DataResponse {
	v.manifest = m
	if err := checkRequiredFields(m, v); err != nil {
		return backend.ErrDataResponse(backend.StatusBadRequest, err.Error())
	}
	stmt, err := compileSQL(m.Driver, qt, v, q.Interval)
	if err != nil {
		return backend.ErrDataResponse(backend.StatusBadRequest, err.Error())
	}
	meta := sqlMeta(m.Name, draft, stmt.SQL)
	db, err := d.sqlDB(m)
	if err != nil {
		return withMeta(d.poolFailure(err), q.RefID, meta)
	}
	frame, err := db.Query(ctx, stmt)
	if err != nil {
		return withMeta(d.databaseFailure(err), q.RefID, meta)
	}
	frame, err = shapeResult(frame, qt)
	if err != nil {
		return withMeta(backend.ErrDataResponseWithSource(backend.StatusBadRequest, backend.ErrorSourceDownstream, fmt.Sprintf("query %q: %v", qt.ID, err)), q.RefID, meta)
	}
	frame.Name = qt.ID
	frame.RefID = q.RefID
	mergeMeta(frame, meta)
	return backend.DataResponse{Frames: data.Frames{frame}}
}

// shapeResult applies the query's format (SQL-FR-06): time_series sorts by
// time and turns a long result into wide series; table keeps the rows.
func shapeResult(frame *data.Frame, qt *manifest.QueryType) (*data.Frame, error) {
	if qt.ResultFormat() != manifest.FormatTimeSeries {
		return frame, nil
	}
	return sqlrun.ToTimeSeries(frame)
}

// compileSQL turns the query's template into a statement for the driver.
func compileSQL(driver string, qt *manifest.QueryType, v vars, interval time.Duration) (sqltemplate.Statement, error) {
	dialect, err := sqltemplate.DialectFor(driver)
	if err != nil {
		return sqltemplate.Statement{}, err
	}
	stmt, err := dialect.Compile(sqltemplate.Input{
		Template: qt.SQL,
		From:     v.from,
		To:       v.to,
		Interval: interval,
		Lookup:   v.sqlValue(qt),
	})
	if err != nil {
		return sqltemplate.Statement{}, fmt.Errorf("query %q: %w", qt.ID, err)
	}
	return stmt, nil
}

// sqlValue resolves a reference to a value that is bound as it is: a declared
// param (NULL when it has no value) or a connection field.
func (v vars) sqlValue(qt *manifest.QueryType) func(string) (any, bool) {
	declared := make(map[string]bool, len(qt.Params))
	for _, p := range qt.Params {
		declared[p.Key] = true
	}
	return func(name string) (any, bool) {
		if key, ok := strings.CutPrefix(name, "config."); ok {
			return v.configValue(key), true
		}
		if !declared[name] {
			return nil, false
		}
		return v.params[name], true
	}
}

// configValue is a connection field's value: the secret, the stored value or
// the manifest's default, in that order; nil when none is set.
func (v vars) configValue(key string) any {
	if s, ok := v.settings.SecretConfig[key]; ok && s != "" {
		return s
	}
	if x, ok := v.settings.Config[key]; ok && x != nil && x != "" {
		return x
	}
	if v.manifest != nil {
		if s := v.manifest.FieldDefault(key); s != "" {
			return s
		}
	}
	return nil
}

// sqlMeta shows the compiled statement, with its placeholders, in the query
// inspector; bound values are not part of it.
func sqlMeta(manifestName string, draft bool, sql string) *data.FrameMeta {
	return &data.FrameMeta{
		ExecutedQueryString: sql,
		Custom:              map[string]any{"manifest": manifestName, "draft": draft},
	}
}

// mergeMeta adds the query's metadata to a frame, keeping its notices (the
// row limit warning) and its type (wide time series, SQL-FR-06).
func mergeMeta(frame *data.Frame, meta *data.FrameMeta) {
	if frame.Meta != nil {
		meta.Notices = frame.Meta.Notices
		meta.Type = frame.Meta.Type
		meta.TypeVersion = frame.Meta.TypeVersion
	}
	frame.SetMeta(meta)
}

// databaseFailure words a failed statement. Database and network errors are
// downstream; a timeout gets a gateway-timeout status; a host policy refusal
// is forbidden.
func (d *Datasource) databaseFailure(err error) backend.DataResponse {
	msg := d.redact(err.Error())
	switch {
	case netguard.IsBlocked(err):
		return backend.ErrDataResponse(backend.StatusForbidden, msg)
	case sqlrun.IsTimeout(err):
		return backend.ErrDataResponseWithSource(backend.StatusTimeout, backend.ErrorSourceDownstream, msg)
	default:
		return backend.ErrDataResponseWithSource(backend.StatusBadGateway, backend.ErrorSourceDownstream, msg)
	}
}

// poolFailure words a pool that couldn't be had: a closed connection is
// unavailable and worth retrying; anything else is invalid settings.
func (d *Datasource) poolFailure(err error) backend.DataResponse {
	if errors.Is(err, errConnectionClosed) {
		return backend.ErrDataResponseWithSource(http.StatusServiceUnavailable, backend.ErrorSourcePlugin, err.Error())
	}
	return backend.ErrDataResponse(backend.StatusBadRequest, d.redact(err.Error()))
}

// sqlHealth backs Save & test for a sql connection (SQL-FR-07): it validates
// the settings for the driver, connects through the host policy, runs
// SELECT 1 and reports the server version.
func (d *Datasource) sqlHealth(ctx context.Context, m *manifest.Manifest) (*backend.CheckHealthResult, error) {
	if err := checkRuntime(m); err != nil {
		return d.unhealthy(err)
	}
	db, err := d.sqlDB(m)
	if err != nil {
		return d.unhealthy(err)
	}
	version, err := db.Check(ctx)
	if err != nil {
		return d.unhealthy(err)
	}
	return &backend.CheckHealthResult{
		Status:  backend.HealthStatusOk,
		Message: fmt.Sprintf("Connected to %s %s at %s using manifest %s", m.Driver, version, d.settings.Host, m.Name),
	}, nil
}
