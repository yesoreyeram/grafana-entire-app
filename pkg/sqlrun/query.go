package sqlrun

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/go-sql-driver/mysql"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/grafana-plugin-sdk-go/data/sqlutil"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqltemplate"
)

// pgQueryCanceled is PostgreSQL's SQLSTATE for a statement stopped by
// statement_timeout or a cancel request.
const pgQueryCanceled = "57014"

// MySQL's and MariaDB's error numbers for a statement stopped by their
// max_execution_time and max_statement_time settings.
const (
	mysqlQueryTimeout   = 3024
	mariadbQueryTimeout = 1969
)

// QueryOption changes how one statement's results are read.
type QueryOption func(*decimalReader)

// WithholdDecimals nulls every decimal for which hide is true. hide gets the
// text the database sent, before it is rounded to a float64.
func WithholdDecimals(hide func(decimal string) bool) QueryOption {
	return func(r *decimalReader) { r.withhold = hide }
}

// Query runs a statement in a read-only transaction and returns its rows as a
// frame whose fields are typed from the column metadata (SQL-FR-06). Rows past
// the row limit are dropped and the frame carries a warning notice.
func (d *DB) Query(ctx context.Context, stmt sqltemplate.Statement, opts ...QueryOption) (*data.Frame, error) {
	var decimals decimalReader
	for _, opt := range opts {
		opt(&decimals)
	}
	converters := append(decimals.converters(d.driver.decimals), d.driver.converters...)
	ctx, cancel := d.withTimeout(ctx)
	defer cancel()
	var frame *data.Frame
	err := d.readOnly(ctx, func(ctx context.Context, q queryer) error {
		rows, err := q.QueryContext(ctx, stmt.SQL, stmt.Args...)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		frame, err = sqlutil.FrameFromRows(rows, d.limits.RowLimit, converters...)
		if err != nil {
			return fmt.Errorf("reading the results: %w", err)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, d.describe(ctx, err)
	}
	return frame, nil
}

// queryer is what a statement runs on: a transaction, or the connection
// itself on databases without transactions.
type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// readOnly runs fn in a read-only transaction (SQL-NFR-01) and always rolls it
// back, so even a statement that slips past the read-only mode changes nothing.
// Databases without read-only transactions (SQL Server) get an ordinary
// transaction, which the rollback undoes unless the statement commits it.
// Databases without transactions (ClickHouse) run fn on the connection, made
// read-only by the driver's session hook.
//
// The session hook runs on the same connection before every statement, so a
// statement that switched the session back in an earlier query doesn't carry
// over.
func (d *DB) readOnly(ctx context.Context, fn func(context.Context, queryer) error) error {
	conn, err := d.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if d.session != nil {
		if ctx, err = d.session(ctx, conn, d.limits); err != nil {
			return fmt.Errorf("could not prepare the session: %w", err)
		}
	}
	if d.driver.noTransactions {
		return fn(ctx, conn)
	}
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: !d.driver.rollbackOnly})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	return fn(ctx, tx)
}

// describe words a failed statement; a timeout says so (SQL-NFR-02).
func (d *DB) describe(ctx context.Context, err error) error {
	if IsTimeout(err) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &TimeoutError{Limit: d.limits.Timeout.String(), Err: err}
	}
	return err
}

// TimeoutError is a statement or connection that ran past the connection's timeout.
type TimeoutError struct {
	Limit string
	Err   error
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("the query ran longer than the connection's timeout of %s: %v", e.Limit, e.Err)
}

func (e *TimeoutError) Unwrap() error { return e.Err }

// IsTimeout reports whether err is a timeout: the context deadline, a network
// timeout (a driver's socket read deadline) or a statement canceled by the
// database's own statement timeout.
func IsTimeout(err error) bool {
	var te *TimeoutError
	if errors.As(err, &te) || errors.Is(err, context.DeadlineExceeded) || pgconn.Timeout(err) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == pgQueryCanceled
	}
	var myErr *mysql.MySQLError
	if errors.As(err, &myErr) {
		return myErr.Number == mysqlQueryTimeout || myErr.Number == mariadbQueryTimeout
	}
	var chErr *clickhouse.Exception
	return errors.As(err, &chErr) && chErr.Code == clickhouseTimeoutExceeded
}
