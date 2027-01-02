package sqlrun

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

func TestOpenRefusesUnsafeOptions(t *testing.T) {
	cases := []struct {
		name   string
		driver string
		opts   func(*Options)
		want   string
	}{
		{"driver without a runtime", "oracle", func(*Options) {}, "the oracle driver isn't available in this version of Entire: supported sql drivers are clickhouse, mssql, mysql, postgres"},
		{"no policy dialer", manifest.DriverPostgres, func(o *Options) { o.Dial = nil }, "dialer that applies the host policy"},
		{"no timeout", manifest.DriverPostgres, func(o *Options) { o.Limits.Timeout = 0 }, "positive statement timeout"},
		{"no row limit", manifest.DriverPostgres, func(o *Options) { o.Limits.RowLimit = 0 }, "positive row limit"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ep := postgresEndpoint()
			ep.Driver = c.driver
			opts := testOptions()
			c.opts(&opts)
			db, err := Open(ep, opts)
			if err == nil {
				_ = db.Close()
				t.Fatal("Open succeeded")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want it to contain %q", err, c.want)
			}
		})
	}
}

func TestOpenAppliesPoolLimits(t *testing.T) {
	db, err := Open(postgresEndpoint(), testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := db.db.Stats().MaxOpenConnections; got != MaxOpenConns {
		t.Errorf("max open = %d, want %d", got, MaxOpenConns)
	}
}

func TestSupported(t *testing.T) {
	if !Supported(manifest.DriverPostgres) || !Supported(manifest.DriverMySQL) || !Supported(manifest.DriverMSSQL) || !Supported(manifest.DriverClickHouse) || Supported("sqlite") {
		t.Error("Supported disagrees with the drivers in this build")
	}
}

func TestConnectTimeout(t *testing.T) {
	if got := connectTimeout(Limits{Timeout: 3 * time.Second}); got != 3*time.Second {
		t.Errorf("short statement timeout: connect timeout = %v, want 3s", got)
	}
	if got := connectTimeout(Limits{Timeout: time.Minute}); got != maxConnectTimeout {
		t.Errorf("long statement timeout: connect timeout = %v, want %v", got, maxConnectTimeout)
	}
}

func TestIsTimeout(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"context deadline", fmt.Errorf("query: %w", context.DeadlineExceeded), true},
		{"server statement timeout", &pgconn.PgError{Code: pgQueryCanceled}, true},
		{"wrapped timeout error", fmt.Errorf("x: %w", &TimeoutError{Limit: "1s", Err: errors.New("slow")}), true},
		{"syntax error", &pgconn.PgError{Code: "42601"}, false},
		{"clickhouse max_execution_time", fmt.Errorf("query: %w", &clickhouse.Exception{Code: clickhouseTimeoutExceeded}), true},
		{"clickhouse readonly refusal", &clickhouse.Exception{Code: 164}, false},
		{"socket read deadline", fmt.Errorf("reading the results: %w", &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}), true},
		{"connection reset", &net.OpError{Op: "read", Err: errors.New("connection reset by peer")}, false},
		{"canceled by the user", context.Canceled, false},
		{"other error", errors.New("connection refused"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IsTimeout(c.err); got != c.want {
				t.Errorf("IsTimeout = %v, want %v", got, c.want)
			}
		})
	}
}
