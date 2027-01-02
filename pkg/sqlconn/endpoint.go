// Package sqlconn turns a sql connection's settings into a validated endpoint
// (SQL-FR-02): where the database listens, which database and user to use,
// and how to secure the connection with TLS.
//
// Drivers build their connection configuration from an Endpoint's fields,
// never from a DSN string a user typed, so a field value can't add driver
// options (for example a second host or a disabled TLS check).
package sqlconn

import (
	"crypto/tls"
	"errors"
	"fmt"
	"math"
	"net"
	"strconv"

	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

// TLS modes a sql connection can choose.
const (
	// TLSVerifyFull encrypts the connection and verifies the server's
	// certificate and host name. It is the default.
	TLSVerifyFull = "verify-full"
	// TLSDisable sends traffic, credentials included, unencrypted. Meant for
	// local development databases.
	TLSDisable = "disable"
)

// maxNameLength bounds database and user names; every supported database
// limits identifiers to 128 characters or fewer.
const maxNameLength = 128

// defaultPorts are each driver's standard port, used when a connection
// leaves the port empty. ClickHouse uses its native protocol port.
var defaultPorts = map[string]uint16{
	manifest.DriverPostgres:   5432,
	manifest.DriverMySQL:      3306,
	manifest.DriverMSSQL:      1433,
	manifest.DriverClickHouse: 9000,
}

// defaultTLSPorts override defaultPorts for drivers that listen for TLS on a
// separate port (SQL-FR-14): ClickHouse serves its secure native protocol
// on 9440, and a TLS handshake on 9000 would fail.
var defaultTLSPorts = map[string]uint16{
	manifest.DriverClickHouse: 9440,
}

// databaseOptional lists the drivers that fall back to the user's default
// database when the connection names none.
var databaseOptional = map[string]bool{
	manifest.DriverMSSQL:      true,
	manifest.DriverClickHouse: true,
}

// Endpoint is a validated sql connection target.
type Endpoint struct {
	Driver string
	Host   string
	// Port is validated to 1-65535; uint16 keeps every driver's conversion
	// a widening one (CI-FR-07).
	Port     uint16
	Database string
	Username string
	Password string
	// TLS is nil when the connection disables TLS.
	TLS *tls.Config
}

// Address is host:port, with IPv6 hosts in brackets.
func (e *Endpoint) Address() string {
	return net.JoinHostPort(e.Host, strconv.FormatUint(uint64(e.Port), 10))
}

// DefaultPort is the port a driver uses when the connection sets none; with
// TLS on, it is the driver's TLS port where that differs (SQL-FR-14).
func DefaultPort(driver string, withTLS bool) (uint16, bool) {
	if p, ok := defaultTLSPorts[driver]; ok && withTLS {
		return p, true
	}
	p, ok := defaultPorts[driver]
	return p, ok
}

// FromSettings validates a connection's settings for a driver and returns
// its endpoint. Errors name the setting to fix and never contain the
// password or a PEM block.
func FromSettings(driver string, s *models.PluginSettings) (*Endpoint, error) {
	if _, ok := defaultPorts[driver]; !ok {
		return nil, fmt.Errorf("unknown sql driver %q", driver)
	}
	if err := checkHost(s.Host); err != nil {
		return nil, err
	}
	tlsConfig, err := tlsConfigFor(s)
	if err != nil {
		return nil, err
	}
	defaultPort, _ := DefaultPort(driver, tlsConfig != nil)
	port, err := portOrDefault(s.Port, defaultPort)
	if err != nil {
		return nil, err
	}
	if err := checkDatabase(driver, s.Database); err != nil {
		return nil, err
	}
	if err := checkUsername(s.Username); err != nil {
		return nil, err
	}
	password, err := s.Password.Use(&models.UsedSet{}, models.PositionSQLLogin)
	if err != nil {
		return nil, err
	}
	return &Endpoint{
		Driver:   driver,
		Host:     s.Host,
		Port:     port,
		Database: s.Database,
		Username: s.Username,
		Password: password,
		TLS:      tlsConfig,
	}, nil
}

// portOrDefault reads jsonData.port: unset means the driver's default port.
func portOrDefault(port float64, defaultPort uint16) (uint16, error) {
	if port == 0 {
		return defaultPort, nil
	}
	if math.IsNaN(port) || port != math.Trunc(port) || port < 1 || port > 65535 {
		return 0, fmt.Errorf("port must be a whole number from 1 to 65535, got %v", port)
	}
	return uint16(port), nil
}

func checkDatabase(driver, database string) error {
	if database == "" {
		if databaseOptional[driver] {
			return nil
		}
		return fmt.Errorf("database is required for %s connections: the name of the database to query", driver)
	}
	return checkName("database", database)
}

func checkUsername(username string) error {
	if username == "" {
		return errors.New("username is required: use a database user that can only read")
	}
	return checkName("username", username)
}

// checkName refuses names that are too long or hold control characters,
// which no database accepts and which would garble error messages and logs.
func checkName(setting, value string) error {
	if len(value) > maxNameLength {
		return fmt.Errorf("%s must be at most %d characters", setting, maxNameLength)
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%s must not contain control characters", setting)
		}
	}
	return nil
}
