package sqlrun

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqlconn"
)

// applicationName identifies Entire's sessions in pg_stat_activity.
const applicationName = "grafana-entire"

// openPostgres creates a PostgreSQL pool with pgx.
func openPostgres(ep *sqlconn.Endpoint, opts Options) (*sql.DB, error) {
	cfg, err := postgresConfig(ep, opts)
	if err != nil {
		return nil, err
	}
	return stdlib.OpenDB(*cfg), nil
}

// postgresConfig builds the pgx configuration from the endpoint's fields only.
//
// pgx starts from the PG* environment variables, the service file and the
// password file of the Grafana server. Every setting that decides where to
// connect, as whom, how securely and with which session defaults is replaced
// here, so none of them reach a connection a user configured.
func postgresConfig(ep *sqlconn.Endpoint, opts Options) (*pgx.ConnConfig, error) {
	cfg, err := pgx.ParseConfig("")
	if err != nil {
		return nil, fmt.Errorf("could not prepare the PostgreSQL configuration: %w", err)
	}
	cfg.Host = ep.Host
	cfg.Port = uint16(ep.Port) // #nosec G115 -- sqlconn validates 1-65535
	cfg.Database = ep.Database
	cfg.User = ep.Username
	cfg.Password = ep.Password
	cfg.TLSConfig = ep.TLS
	cfg.ConnectTimeout = connectTimeout(opts.Limits)
	cfg.DialFunc = pgconn.DialFunc(opts.Dial)
	cfg.LookupFunc = passHostToDialer
	cfg.Fallbacks = nil
	cfg.KerberosSrvName = ""
	cfg.KerberosSpn = ""
	cfg.SSLNegotiation = ""
	cfg.SSLCertMode = ""
	cfg.ValidateConnect = nil
	cfg.AfterConnect = nil
	cfg.RuntimeParams = postgresSessionDefaults(opts.Limits)
	return cfg, nil
}

// postgresSessionDefaults make every session read-only (SQL-NFR-01) and stop
// statements server-side when the timeout passes (SQL-NFR-02), in addition to
// the read-only transaction and the context deadline of each query.
func postgresSessionDefaults(l Limits) map[string]string {
	return map[string]string{
		"application_name":              applicationName,
		"default_transaction_read_only": "on",
		"statement_timeout":             strconv.FormatInt(l.Timeout.Milliseconds(), 10),
	}
}

// passHostToDialer hands the host name to the dialer unresolved: the host
// policy's dialer resolves it and checks the address it actually connects to,
// which a lookup here would bypass.
func passHostToDialer(_ context.Context, host string) ([]string, error) {
	return []string{host}, nil
}
