package sqlrun

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/grafana-plugin-sdk-go/data/sqlutil"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqlconn"
)

// openMySQL creates a MySQL or MariaDB pool with go-sql-driver/mysql.
func openMySQL(ep *sqlconn.Endpoint, opts Options) (*sql.DB, error) {
	connector, err := mysql.NewConnector(mysqlConfig(ep, opts))
	if err != nil {
		return nil, fmt.Errorf("could not prepare the MySQL configuration: %w", err)
	}
	return sql.OpenDB(connector), nil
}

// mysqlConfig builds the driver configuration from the endpoint's fields
// only, never from a DSN string, so a value can't add driver options.
//
// The driver features that reach beyond the query are switched off: reading
// files on the Grafana server (LOAD DATA LOCAL INFILE), sending the password
// in clear text or with the pre-4.1 hash, falling back to an unencrypted
// connection when TLS was asked for, and several statements in one string.
// Values are bound by the server (prepared statements), never interpolated
// into the SQL by the client.
func mysqlConfig(ep *sqlconn.Endpoint, opts Options) *mysql.Config {
	cfg := mysql.NewConfig()
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(ep.Host, strconv.Itoa(ep.Port))
	cfg.DBName = ep.Database
	cfg.User = ep.Username
	cfg.Passwd = ep.Password
	cfg.TLS = ep.TLS
	cfg.TLSConfig = ""
	cfg.Timeout = connectTimeout(opts.Limits)
	cfg.DialFunc = opts.Dial
	cfg.Logger = mysqlLogger{}
	cfg.AllowAllFiles = false
	cfg.AllowCleartextPasswords = false
	cfg.AllowFallbackToPlaintext = false
	cfg.AllowOldPasswords = false
	cfg.InterpolateParams = false
	cfg.MultiStatements = false
	cfg.ParseTime = true
	cfg.Params = map[string]string{}
	cfg.ConnectionAttributes = "program_name:" + applicationName
	return cfg
}

// MySQL's and MariaDB's names for the session's server-side statement
// timeout (SQL-NFR-07). MySQL counts milliseconds and applies it to SELECT
// statements; MariaDB counts seconds and applies it to every statement.
const (
	mysqlTimeoutVariable   = "max_execution_time"
	mariadbTimeoutVariable = "max_statement_time"
)

// mysqlUnknownVariable is the error number of a SET naming a system variable
// the server doesn't have (ER_UNKNOWN_SYSTEM_VARIABLE).
const mysqlUnknownVariable = 1193

// execer runs a statement that returns no rows; *sql.Conn is one.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// mysqlSession prepares the connections of one MySQL or MariaDB pool before
// every statement.
type mysqlSession struct {
	// mariadb is set once the server refused MySQL's timeout variable, so
	// later statements of the pool set MariaDB's directly.
	mariadb atomic.Bool
}

// newMySQLSession returns the session hook of a new pool.
func newMySQLSession() sessionHook {
	return (&mysqlSession{}).prepare
}

// prepare makes the session read-only (SQL-NFR-01) and sets the server-side
// statement timeout (SQL-NFR-07) before every statement: MySQL commits DDL
// implicitly, so a read-only transaction alone doesn't stop CREATE or DROP,
// and an earlier statement may have switched the mode back or changed the
// timeout. The timeout stops the statement on the server; without it the
// context deadline only closes the connection and the server keeps running
// the statement.
func (s *mysqlSession) prepare(ctx context.Context, conn *sql.Conn, l Limits) (context.Context, error) {
	return ctx, s.apply(ctx, conn, l)
}

func (s *mysqlSession) apply(ctx context.Context, conn execer, l Limits) error {
	if _, err := conn.ExecContext(ctx, "SET SESSION TRANSACTION READ ONLY"); err != nil {
		return fmt.Errorf("could not make the session read-only: %w", err)
	}
	if err := s.setStatementTimeout(ctx, conn, l.Timeout); err != nil {
		return fmt.Errorf("could not set the server-side statement timeout: %w", err)
	}
	return nil
}

// setStatementTimeout sets MySQL's max_execution_time, or MariaDB's
// max_statement_time once the server has refused MySQL's variable. A server
// with neither is refused rather than left without a server-side timeout.
func (s *mysqlSession) setStatementTimeout(ctx context.Context, conn execer, timeout time.Duration) error {
	if !s.mariadb.Load() {
		_, err := conn.ExecContext(ctx, mysqlTimeoutStatement(timeout))
		if !isUnknownVariable(err) {
			return err
		}
		s.mariadb.Store(true)
	}
	_, err := conn.ExecContext(ctx, mariadbTimeoutStatement(timeout))
	return err
}

// mysqlTimeoutStatement sets MySQL's timeout in whole milliseconds. The value
// is a number formatted here, never text from a manifest or a query.
func mysqlTimeoutStatement(timeout time.Duration) string {
	return "SET SESSION " + mysqlTimeoutVariable + " = " + strconv.FormatInt(timeout.Milliseconds(), 10)
}

// mariadbTimeoutStatement sets MariaDB's timeout in seconds, to the
// millisecond.
func mariadbTimeoutStatement(timeout time.Duration) string {
	return "SET SESSION " + mariadbTimeoutVariable + " = " + strconv.FormatFloat(timeout.Seconds(), 'f', 3, 64)
}

// isUnknownVariable reports whether err is the server refusing a system
// variable it doesn't have.
func isUnknownVariable(err error) bool {
	var myErr *mysql.MySQLError
	return errors.As(err, &myErr) && myErr.Number == mysqlUnknownVariable
}

// mysqlLogger sends the driver's own messages (dropped connections, protocol
// errors) to the plugin log at debug level instead of the process's stderr.
// They carry no credentials.
type mysqlLogger struct{}

func (mysqlLogger) Print(v ...any) {
	log.DefaultLogger.Debug("mysql driver", "message", fmt.Sprint(v...))
}

// mysqlConverters read DECIMAL columns, which the driver returns as text, as
// numbers, so sums and averages can be graphed (as Grafana's MySQL
// datasource does). Values beyond float64 precision are rounded.
var mysqlConverters = []sqlutil.Converter{{
	Name:          "mysql decimal",
	InputScanType: reflect.TypeFor[sql.NullString](),
	InputTypeName: "DECIMAL",
	FrameConverter: sqlutil.FrameConverter{
		FieldType:     data.FieldTypeNullableFloat64,
		ConverterFunc: decimalToFloat,
	},
}}

// decimalToFloat converts a scanned DECIMAL to a nullable float64.
func decimalToFloat(in any) (any, error) {
	ns, ok := in.(*sql.NullString)
	if !ok {
		return nil, fmt.Errorf("decimal converter: unexpected input %T", in)
	}
	if !ns.Valid {
		return (*float64)(nil), nil
	}
	f, err := strconv.ParseFloat(ns.String, 64)
	if err != nil {
		return nil, fmt.Errorf("could not read decimal %q: %w", ns.String, err)
	}
	return &f, nil
}
