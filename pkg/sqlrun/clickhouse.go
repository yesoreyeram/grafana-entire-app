package sqlrun

import (
	"context"
	"crypto/tls"
	"database/sql"
	"fmt"
	"math"
	"net"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/grafana-plugin-sdk-go/data/sqlutil"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqlconn"
)

// clickhouseReadGrace is how much longer the driver waits for a server reply
// than the statement timeout, so the server's max_execution_time and the
// context deadline stop a slow query before the socket read deadline does.
const clickhouseReadGrace = 5 * time.Second

// clickhouseTimeoutExceeded is ClickHouse's TIMEOUT_EXCEEDED error code, for a
// query stopped by max_execution_time.
const clickhouseTimeoutExceeded = 159

// ClickHouse's readonly levels: 0 allows everything, 1 allows reads only and
// no setting changes, 2 allows reads and setting changes other than readonly.
const (
	clickhouseReadWrite     = 0
	clickhouseReadOnly      = 1
	clickhouseReadOnlyLevel = "SELECT toUInt8(getSetting('readonly'))"
)

// openClickHouse creates a ClickHouse pool with clickhouse-go over the native
// protocol.
func openClickHouse(ep *sqlconn.Endpoint, opts Options) (*sql.DB, error) {
	return clickhouse.OpenDB(clickhouseOptions(ep, opts)), nil
}

// clickhouseOptions builds the driver configuration from the endpoint's
// fields only, never from a DSN string, so a value can't add driver options.
//
// Only the native protocol is used: the HTTP protocol would follow the
// Grafana server's proxy variables. Connections dial through the host policy
// and are then wrapped in TLS here, because the driver skips its own TLS when
// it is given a dialer.
func clickhouseOptions(ep *sqlconn.Endpoint, opts Options) *clickhouse.Options {
	dialer := clickhouseDialer{dial: opts.Dial, timeout: connectTimeout(opts.Limits)}
	if ep.TLS != nil {
		dialer.tls = ep.TLS.Clone()
	}
	return &clickhouse.Options{
		Protocol: clickhouse.Native,
		Addr:     []string{ep.Address()},
		Auth: clickhouse.Auth{
			Database: ep.Database,
			Username: ep.Username,
			Password: ep.Password,
		},
		ClientInfo: clickhouse.ClientInfo{
			Products: []struct{ Name, Version string }{{Name: applicationName}},
		},
		DialContext:     dialer.DialContext,
		DialTimeout:     connectTimeout(opts.Limits),
		ReadTimeout:     opts.Limits.Timeout + clickhouseReadGrace,
		MaxOpenConns:    MaxOpenConns,
		MaxIdleConns:    MaxIdleConns,
		ConnMaxLifetime: ConnMaxLifetime,
		Settings:        clickhouse.Settings{},
	}
}

// clickhouseDialer connects through the host policy's dialer, which resolves
// the host and checks the address it connects to, then completes the TLS
// handshake when the connection verifies the server.
type clickhouseDialer struct {
	dial    netguard.DialFunc
	tls     *tls.Config
	timeout time.Duration
}

// DialContext connects to addr within the connect timeout.
func (d clickhouseDialer) DialContext(ctx context.Context, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()
	conn, err := d.dial(ctx, "tcp", addr)
	if err != nil || d.tls == nil {
		return conn, err
	}
	tlsConn := tls.Client(conn, d.tls)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("TLS handshake with %s failed: %w", addr, err)
	}
	return tlsConn, nil
}

// clickhouseReadOnlySession returns the context a ClickHouse statement runs
// with (SQL-NFR-01, SQL-NFR-02). ClickHouse has no transactions, so the
// statement itself carries the settings that make it read-only:
//
//   - A user whose profile allows writes (readonly 0) gets readonly=1, which
//     refuses writes, DDL, table functions that reach other systems (url,
//     file, remote, s3) and setting changes in the statement, and
//     max_execution_time, which stops the query on the server.
//   - A user whose profile is readonly 2 can't be raised to 1, but may set
//     max_execution_time; the profile already refuses writes.
//   - A user whose profile is readonly 1 may change no setting; the profile
//     refuses writes and the context deadline stops the query.
//
// The level is read on the statement's own connection every time, so a
// profile changed on the server is followed and never assumed.
func clickhouseReadOnlySession(ctx context.Context, conn *sql.Conn, l Limits) (context.Context, error) {
	var level uint8
	if err := conn.QueryRowContext(ctx, clickhouseReadOnlyLevel).Scan(&level); err != nil {
		return nil, fmt.Errorf("could not read the session's readonly setting: %w", err)
	}
	settings := clickhouseStatementSettings(level, l)
	if len(settings) == 0 {
		return ctx, nil
	}
	return clickhouse.Context(ctx, clickhouse.WithSettings(settings)), nil
}

// clickhouseStatementSettings are the settings sent with a statement for the
// session's readonly level.
func clickhouseStatementSettings(level uint8, l Limits) clickhouse.Settings {
	timeout := clickhouseSeconds(l.Timeout)
	switch level {
	case clickhouseReadWrite:
		return clickhouse.Settings{"readonly": clickhouseReadOnly, "max_execution_time": timeout}
	case clickhouseReadOnly:
		return nil
	default:
		return clickhouse.Settings{"max_execution_time": timeout}
	}
}

// clickhouseSeconds rounds a timeout up to whole seconds, at least one.
func clickhouseSeconds(d time.Duration) int64 {
	return max(1, int64(math.Ceil(d.Seconds())))
}

// clickhouseConverters type the columns sqlutil can't read on its own
// (SQL-FR-06):
//
//   - Decimal columns, which the driver returns as text, become numbers, so
//     sums and averages can be graphed (values beyond float64 precision are
//     rounded), as for MySQL and SQL Server.
//   - Nullable columns, which the driver reports with pointer scan types that
//     sqlutil scans without a NULL, are scanned through sql.Null.
//
// Other types sqlutil doesn't know (UUID, IPv4, Int128, Array, Map) become
// text.
var clickhouseConverters = []sqlutil.Converter{
	{
		Name:           "clickhouse decimal",
		InputScanType:  reflect.TypeFor[sql.NullString](),
		InputTypeRegex: regexp.MustCompile(`^(Nullable\()?Decimal\(`),
		FrameConverter: sqlutil.FrameConverter{FieldType: data.FieldTypeNullableFloat64, ConverterFunc: decimalToFloat},
	},
	clickhouseNullable[int8]("Int8"),
	clickhouseNullable[int16]("Int16"),
	clickhouseNullable[int32]("Int32"),
	clickhouseNullable[int64]("Int64"),
	clickhouseNullable[uint8]("UInt8"),
	clickhouseNullable[uint16]("UInt16"),
	clickhouseNullable[uint32]("UInt32"),
	clickhouseNullable[uint64]("UInt64"),
	clickhouseNullable[float32]("Float32"),
	clickhouseNullable[float64]("Float64"),
	clickhouseNullable[bool]("Bool"),
	clickhouseNullable[string]("String", "FixedString(", "Enum8(", "Enum16("),
	clickhouseNullable[time.Time]("Date", "Date32", "DateTime", "DateTime(", "DateTime64("),
}

// clickhouseNullable reads Nullable columns whose inner type is one of
// types (a name ending in "(" matches any parameters) as nullable T.
func clickhouseNullable[T any](types ...string) sqlutil.Converter {
	return sqlutil.Converter{
		Name:             "clickhouse nullable " + reflect.TypeFor[T]().String(),
		InputScanType:    reflect.TypeFor[sql.Null[T]](),
		InputTypeMatcher: func(dbType string) bool { return clickhouseNullableOf(dbType, types) },
		FrameConverter: sqlutil.FrameConverter{
			FieldType:     data.FieldTypeFor((*T)(nil)),
			ConverterFunc: nullToPointer[T],
		},
	}
}

// clickhouseNullableOf reports whether dbType is Nullable(X), also inside
// LowCardinality, with X one of types.
func clickhouseNullableOf(dbType string, types []string) bool {
	inner, _ := unwrapType(dbType, "LowCardinality")
	inner, ok := unwrapType(inner, "Nullable")
	if !ok {
		return false
	}
	for _, t := range types {
		if inner == t || (strings.HasSuffix(t, "(") && strings.HasPrefix(inner, t)) {
			return true
		}
	}
	return false
}

// unwrapType returns X of a type name wrapper(X), and whether it had the wrapper.
func unwrapType(dbType, wrapper string) (string, bool) {
	inner, ok := strings.CutPrefix(dbType, wrapper+"(")
	if !ok || !strings.HasSuffix(inner, ")") {
		return dbType, false
	}
	return strings.TrimSuffix(inner, ")"), true
}

// nullToPointer converts a scanned sql.Null to a pointer, nil for NULL.
func nullToPointer[T any](in any) (any, error) {
	n, ok := in.(*sql.Null[T])
	if !ok {
		return nil, fmt.Errorf("nullable converter: unexpected input %T", in)
	}
	if !n.Valid {
		return (*T)(nil), nil
	}
	v := n.V
	return &v, nil
}
