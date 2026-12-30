// Package sqlrun runs compiled SQL statements against a sql connection's
// database (SQL-FR-03, SQL-FR-05) and turns the results into data frames
// (SQL-FR-06).
//
// Every statement runs in a read-only transaction that is always rolled back
// (SQL-NFR-01), under the connection's statement timeout and row limit
// (SQL-NFR-02). Each connection has one pool with bounded open, idle and
// lifetime limits (SQL-NFR-03), and drivers dial through the host policy's
// dialer (SQL-NFR-06), so a database address is checked before connecting.
package sqlrun

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data/sqlutil"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqlconn"
)

// Pool limits of one connection (SQL-NFR-03). A dashboard runs its panels'
// queries in parallel, so a few connections are kept open; the lifetime bound
// lets pools follow database failovers and DNS changes.
const (
	MaxOpenConns    = 10
	MaxIdleConns    = 2
	ConnMaxLifetime = 30 * time.Minute
	ConnMaxIdleTime = 5 * time.Minute
)

// maxConnectTimeout bounds how long establishing one database connection may
// take, so an unreachable host fails fast even with a long statement timeout.
const maxConnectTimeout = 10 * time.Second

// Limits bound every statement of a connection (SQL-NFR-02).
type Limits struct {
	// Timeout is how long a statement may run, server-side where the driver
	// supports it and always through the context.
	Timeout time.Duration
	// RowLimit is the most rows a statement returns; more are dropped and the
	// frame carries a warning notice.
	RowLimit int64
}

// Options configure a connection's pool.
type Options struct {
	Limits Limits
	// Dial connects to the database. It must check the address against the
	// host policy (netguard.Dialer.DialContext does).
	Dial netguard.DialFunc
}

// sessionHook runs on the connection before every statement and returns the
// context the statement runs with. Databases whose DDL commits implicitly
// (MySQL) make the session read-only there and set the server-side statement
// timeout, since a read-only transaction alone doesn't stop CREATE or DROP and
// a statement may change session settings for the next; ClickHouse returns a
// context carrying its read-only query settings. A hook may keep state for
// its pool, such as the server's flavor.
type sessionHook func(context.Context, *sql.Conn, Limits) (context.Context, error)

// driver is one database family's runtime.
type driver struct {
	// open builds the pool without connecting.
	open func(*sqlconn.Endpoint, Options) (*sql.DB, error)
	// versionQuery returns the server version as one text column.
	versionQuery string
	// newSession, when set, returns the session hook of a new pool (see
	// sessionHook).
	newSession func() sessionHook
	// rollbackOnly marks databases without read-only transactions (SQL
	// Server): statements run in an ordinary transaction that is still always
	// rolled back, and only a read-only database user stops a statement that
	// commits it itself.
	rollbackOnly bool
	// noTransactions marks databases without transactions (ClickHouse):
	// statements run on the connection itself, and prepareSession must make
	// them read-only.
	noTransactions bool
	// decimals are the columns read as text and converted to numbers, so a
	// caller can check every digit first (WithholdDecimals).
	decimals []decimalColumn
	// converters type columns that sqlutil's defaults would leave as text.
	converters []sqlutil.Converter
}

var drivers = map[string]driver{
	manifest.DriverPostgres: {open: openPostgres, versionQuery: "SHOW server_version", decimals: []decimalColumn{{typeName: "NUMERIC"}}},
	manifest.DriverMySQL: {
		open:         openMySQL,
		versionQuery: "SELECT VERSION()",
		newSession:   newMySQLSession,
		decimals:     []decimalColumn{{typeName: "DECIMAL"}},
	},
	manifest.DriverMSSQL: {
		open:         openMSSQL,
		versionQuery: mssqlVersionQuery,
		rollbackOnly: true,
		decimals:     mssqlDecimals,
		converters:   mssqlConverters,
	},
	manifest.DriverClickHouse: {
		open:           openClickHouse,
		versionQuery:   "SELECT version()",
		newSession:     func() sessionHook { return clickhouseReadOnlySession },
		noTransactions: true,
		decimals:       clickhouseDecimals,
		converters:     clickhouseConverters,
	},
}

// Supported reports whether this build can run a driver.
func Supported(name string) bool {
	_, ok := drivers[name]
	return ok
}

// SupportedDrivers lists the drivers this build can run, sorted.
func SupportedDrivers() string {
	names := make([]string, 0, len(drivers))
	for name := range drivers {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// DB is one connection's pool.
type DB struct {
	db      *sql.DB
	driver  driver
	session sessionHook
	limits  Limits
}

// Open creates the pool of an endpoint. It doesn't connect: the first query or
// health check does.
func Open(ep *sqlconn.Endpoint, opts Options) (*DB, error) {
	d, ok := drivers[ep.Driver]
	if !ok {
		return nil, fmt.Errorf("the %s driver isn't available in this version of Entire: supported sql drivers are %s", ep.Driver, SupportedDrivers())
	}
	if err := checkOptions(opts); err != nil {
		return nil, err
	}
	db, err := d.open(ep, opts)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(MaxOpenConns)
	db.SetMaxIdleConns(MaxIdleConns)
	db.SetConnMaxLifetime(ConnMaxLifetime)
	db.SetConnMaxIdleTime(ConnMaxIdleTime)
	pool := &DB{db: db, driver: d, limits: opts.Limits}
	if d.newSession != nil {
		pool.session = d.newSession()
	}
	return pool, nil
}

func checkOptions(opts Options) error {
	switch {
	case opts.Dial == nil:
		return errors.New("sql connections need a dialer that applies the host policy")
	case opts.Limits.Timeout <= 0:
		return errors.New("sql connections need a positive statement timeout")
	case opts.Limits.RowLimit <= 0:
		return errors.New("sql connections need a positive row limit")
	}
	return nil
}

// Close closes the pool and its connections.
func (d *DB) Close() error { return d.db.Close() }

// connectTimeout is the statement timeout, capped at maxConnectTimeout.
func connectTimeout(l Limits) time.Duration {
	return min(l.Timeout, maxConnectTimeout)
}

// withTimeout bounds ctx by the statement timeout.
func (d *DB) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, d.limits.Timeout)
}
