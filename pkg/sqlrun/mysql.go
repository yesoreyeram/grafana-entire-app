package sqlrun

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"reflect"
	"strconv"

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

// mysqlReadOnlySession makes the session read-only before every statement:
// MySQL commits DDL implicitly, so a read-only transaction alone doesn't stop
// CREATE or DROP, and an earlier statement may have switched the mode back.
func mysqlReadOnlySession(ctx context.Context, conn *sql.Conn, _ Limits) (context.Context, error) {
	if _, err := conn.ExecContext(ctx, "SET SESSION TRANSACTION READ ONLY"); err != nil {
		return nil, err
	}
	return ctx, nil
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
