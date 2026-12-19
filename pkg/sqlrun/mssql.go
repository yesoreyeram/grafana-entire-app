package sqlrun

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"reflect"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/grafana-plugin-sdk-go/data/sqlutil"
	mssql "github.com/microsoft/go-mssqldb"
	"github.com/microsoft/go-mssqldb/msdsn"
	"github.com/yesoreyeram/grafana-entire-app/pkg/netguard"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqlconn"
)

// mssqlKeepAlive is the TCP keep-alive period of SQL Server connections, the
// driver's own default.
const mssqlKeepAlive = 30 * time.Second

// mssqlVersionQuery reports the edition and product version, for example
// "Developer Edition (64-bit) 16.0.4135.4". @@VERSION spans several lines.
const mssqlVersionQuery = "SELECT CONCAT(CAST(SERVERPROPERTY('Edition') AS nvarchar(128)), N' ', " +
	"CAST(SERVERPROPERTY('ProductVersion') AS nvarchar(128)))"

// openMSSQL creates a SQL Server or Azure SQL pool with go-mssqldb.
func openMSSQL(ep *sqlconn.Endpoint, opts Options) (*sql.DB, error) {
	connector := mssql.NewConnectorConfig(mssqlConfig(ep, opts))
	connector.Dialer = mssqlDialer{host: ep.Host, dial: opts.Dial, timeout: connectTimeout(opts.Limits)}
	return sql.OpenDB(connector), nil
}

// mssqlConfig builds the driver configuration from the endpoint's fields
// only, never from a connection string, so a value can't add driver options.
//
// The configuration is written out in full instead of starting from the
// driver's defaults, which trust any server certificate. Only TCP is used,
// without an instance name, so the driver never asks the SQL Browser service
// for ports. The user name is required (sqlconn), so the driver never falls
// back to the Grafana process's own Windows identity.
func mssqlConfig(ep *sqlconn.Endpoint, opts Options) msdsn.Config {
	cfg := msdsn.Config{
		Host:               ep.Host,
		Port:               uint64(ep.Port), // #nosec G115 -- sqlconn validates 1-65535
		Database:           ep.Database,
		User:               ep.Username,
		Password:           ep.Password,
		Encryption:         msdsn.EncryptionDisabled,
		AppName:            applicationName,
		DialTimeout:        connectTimeout(opts.Limits),
		KeepAlive:          mssqlKeepAlive,
		Parameters:         map[string]string{},
		Protocols:          []string{"tcp"},
		ProtocolParameters: map[string]any{},
		Encoding:           msdsn.EncodeParameters{Timezone: time.UTC},
	}
	if ep.TLS != nil {
		// Encrypt the whole session and verify the server's certificate and
		// host name; servers the login redirects to are verified by their
		// own name.
		cfg.Encryption = msdsn.EncryptionRequired
		cfg.TLSConfig = ep.TLS.Clone()
	}
	return cfg
}

// mssqlDialer connects through the host policy's dialer. It is a
// mssql.HostDialer, so the driver hands it host names unresolved: the policy
// resolves them and checks the address it connects to, also for a server an
// Azure SQL gateway or availability group redirects the login to.
type mssqlDialer struct {
	host    string
	dial    netguard.DialFunc
	timeout time.Duration
}

var _ mssql.HostDialer = mssqlDialer{}

// DialContext connects within the connect timeout.
func (d mssqlDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()
	return d.dial(ctx, network, addr)
}

// HostName is the configured host; its presence tells the driver not to
// resolve names itself.
func (d mssqlDialer) HostName() string { return d.host }

// mssqlConverters read DECIMAL, NUMERIC, MONEY and SMALLMONEY columns, which
// the driver returns as text, as numbers (values beyond float64 precision are
// rounded), and UNIQUEIDENTIFIER columns, which it returns as bytes in SQL
// Server's mixed byte order, as the text form SQL Server itself shows.
var mssqlConverters = []sqlutil.Converter{
	mssqlDecimalConverter("DECIMAL"),
	mssqlDecimalConverter("MONEY"),
	mssqlDecimalConverter("SMALLMONEY"),
	{
		Name:          "mssql uniqueidentifier",
		InputScanType: reflect.TypeFor[mssql.NullUniqueIdentifier](),
		InputTypeName: "UNIQUEIDENTIFIER",
		FrameConverter: sqlutil.FrameConverter{
			FieldType:     data.FieldTypeNullableString,
			ConverterFunc: uniqueIdentifierToString,
		},
	},
}

func mssqlDecimalConverter(typeName string) sqlutil.Converter {
	return sqlutil.Converter{
		Name:          "mssql " + typeName,
		InputScanType: reflect.TypeFor[sql.NullString](),
		InputTypeName: typeName,
		FrameConverter: sqlutil.FrameConverter{
			FieldType:     data.FieldTypeNullableFloat64,
			ConverterFunc: decimalToFloat,
		},
	}
}

// uniqueIdentifierToString converts a scanned UNIQUEIDENTIFIER to a nullable
// string such as 6F9619FF-8B86-D011-B42D-00C04FC964FF.
func uniqueIdentifierToString(in any) (any, error) {
	id, ok := in.(*mssql.NullUniqueIdentifier)
	if !ok {
		return nil, fmt.Errorf("uniqueidentifier converter: unexpected input %T", in)
	}
	if !id.Valid {
		return (*string)(nil), nil
	}
	s := id.UUID.String()
	return &s, nil
}
