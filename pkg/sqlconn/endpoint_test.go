package sqlconn

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

// valid returns settings every driver accepts; tests change one field.
func valid() *models.PluginSettings {
	s := &models.PluginSettings{Host: "db.internal", Database: "shop", Username: "reader", TLSMode: TLSDisable}
	s.SetSecrets(map[string]string{"password": "s3cret"})
	return s
}

func TestFromSettingsDefaults(t *testing.T) {
	tests := []struct {
		driver string
		port   uint16
	}{
		{manifest.DriverPostgres, 5432},
		{manifest.DriverMySQL, 3306},
		{manifest.DriverMSSQL, 1433},
		{manifest.DriverClickHouse, 9000},
	}
	for _, tt := range tests {
		t.Run(tt.driver, func(t *testing.T) {
			e, err := FromSettings(tt.driver, valid())
			if err != nil {
				t.Fatal(err)
			}
			if e.Port != tt.port || e.Driver != tt.driver || e.Host != "db.internal" || e.Database != "shop" ||
				e.Username != "reader" || e.Password != "s3cret" || e.TLS != nil {
				t.Errorf("unexpected endpoint %+v", e)
			}
		})
	}
}

func TestFromSettingsCoversEveryManifestDriver(t *testing.T) {
	for _, d := range []string{manifest.DriverPostgres, manifest.DriverMySQL, manifest.DriverMSSQL, manifest.DriverClickHouse} {
		for _, withTLS := range []bool{false, true} {
			if _, ok := DefaultPort(d, withTLS); !ok {
				t.Errorf("driver %s has no default port (TLS %v)", d, withTLS)
			}
		}
	}
}

// TestFromSettingsDefaultPortFollowsTLS covers SQL-FR-14: an empty port is
// the driver's TLS port when TLS is on, so ClickHouse reaches its secure
// native port 9440 instead of failing the handshake on 9000.
func TestFromSettingsDefaultPortFollowsTLS(t *testing.T) {
	tests := []struct {
		name    string
		driver  string
		tlsMode string
		port    float64
		want    uint16
	}{
		{"clickhouse with TLS", manifest.DriverClickHouse, TLSVerifyFull, 0, 9440},
		{"clickhouse with the default TLS mode", manifest.DriverClickHouse, "", 0, 9440},
		{"clickhouse without TLS", manifest.DriverClickHouse, TLSDisable, 0, 9000},
		{"clickhouse explicit port wins over the TLS default", manifest.DriverClickHouse, TLSVerifyFull, 9000, 9000},
		{"postgres shares one port for TLS", manifest.DriverPostgres, TLSVerifyFull, 0, 5432},
		{"mysql shares one port for TLS", manifest.DriverMySQL, TLSVerifyFull, 0, 3306},
		{"mssql shares one port for TLS", manifest.DriverMSSQL, TLSVerifyFull, 0, 1433},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := valid()
			s.TLSMode, s.Port = tt.tlsMode, tt.port
			e, err := FromSettings(tt.driver, s)
			if err != nil {
				t.Fatal(err)
			}
			if e.Port != tt.want {
				t.Errorf("Port = %d, want %d", e.Port, tt.want)
			}
		})
	}
}

func TestFromSettingsErrors(t *testing.T) {
	tests := []struct {
		name   string
		driver string
		change func(*models.PluginSettings)
		want   string
	}{
		{"unknown driver", "oracle", func(*models.PluginSettings) {}, `unknown sql driver "oracle"`},
		{"missing host", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Host = "" }, "host is required"},
		{"url as host", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Host = "postgres://db" }, "not a URL"},
		{"host with port", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Host = "db:5432" }, "set it in Port"},
		{"host with path", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Host = "db/x" }, "not a URL"},
		{"host with user", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Host = "u@db" }, "not a URL"},
		{"host list", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Host = "a,b" }, "DNS name"},
		{"host with space", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Host = "db host" }, "DNS name"},
		{"bracketed IPv6", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Host = "[::1]" }, "without brackets"},
		{"IPv6 zone", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Host = "fe80::1%eth0" }, "zone"},
		{"label too long", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Host = strings.Repeat("a", 64) + ".com" }, "DNS name"},
		{"leading hyphen", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Host = "-db" }, "DNS name"},
		{"empty label", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Host = "db..internal" }, "DNS name"},
		{"negative port", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Port = -1 }, "port must be"},
		{"port too big", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Port = 65536 }, "port must be"},
		{"fractional port", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Port = 54.5 }, "port must be"},
		{"postgres needs database", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Database = "" }, "database is required for postgres"},
		{"mysql needs database", manifest.DriverMySQL, func(s *models.PluginSettings) { s.Database = "" }, "database is required for mysql"},
		{"database control char", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Database = "a\nb" }, "database must not contain control characters"},
		{"database too long", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Database = strings.Repeat("d", 129) }, "at most 128"},
		{"missing username", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Username = "" }, "username is required"},
		{"username control char", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Username = "a\x00" }, "username must not contain"},
		{"unknown tls mode", manifest.DriverPostgres, func(s *models.PluginSettings) { s.TLSMode = "require" }, `tls mode must be verify-full or disable, not "require"`},
		{"certs with tls off", manifest.DriverPostgres, func(s *models.PluginSettings) { s.TLSCACert = "x" }, "TLS is disabled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := valid()
			tt.change(s)
			_, err := FromSettings(tt.driver, s)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "s3cret") {
				t.Errorf("error leaks the password: %v", err)
			}
		})
	}
}

func TestFromSettingsAccepts(t *testing.T) {
	tests := []struct {
		name   string
		driver string
		change func(*models.PluginSettings)
		addr   string
	}{
		{"explicit port", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Port = 6432 }, "db.internal:6432"},
		{"IPv4", manifest.DriverMySQL, func(s *models.PluginSettings) { s.Host = "10.0.0.5" }, "10.0.0.5:3306"},
		{"IPv6", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Host = "2001:db8::1" }, "[2001:db8::1]:5432"},
		{"trailing dot", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Host = "db.internal." }, "db.internal.:5432"},
		{"underscore", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Host = "db_1.svc" }, "db_1.svc:5432"},
		{"mssql without database", manifest.DriverMSSQL, func(s *models.PluginSettings) { s.Database = "" }, "db.internal:1433"},
		{"clickhouse without database", manifest.DriverClickHouse, func(s *models.PluginSettings) { s.Database = "" }, "db.internal:9000"},
		{"unicode database", manifest.DriverPostgres, func(s *models.PluginSettings) { s.Database = "données" }, "db.internal:5432"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := valid()
			tt.change(s)
			e, err := FromSettings(tt.driver, s)
			if err != nil {
				t.Fatal(err)
			}
			if got := e.Address(); got != tt.addr {
				t.Errorf("Address() = %q, want %q", got, tt.addr)
			}
		})
	}
}

func TestTLSVerifyFull(t *testing.T) {
	caPEM, certPEM, keyPEM := testPKI(t)
	_, otherCert, otherKey := testPKI(t)

	tests := []struct {
		name    string
		change  func(*models.PluginSettings)
		want    string
		check   func(*testing.T, *tls.Config)
		mode    string
		wantErr bool
	}{
		{
			name:   "default mode verifies with system roots",
			change: func(*models.PluginSettings) {},
			mode:   "",
			check: func(t *testing.T, c *tls.Config) {
				if c.RootCAs != nil || len(c.Certificates) != 0 {
					t.Error("expected system roots and no client certificate")
				}
			},
		},
		{
			name: "custom CA and client certificate",
			change: func(s *models.PluginSettings) {
				s.SetSecrets(map[string]string{"tlsCACert": caPEM, "tlsClientCert": certPEM, "tlsClientKey": keyPEM})
			},
			mode: TLSVerifyFull,
			check: func(t *testing.T, c *tls.Config) {
				if c.RootCAs == nil || len(c.Certificates) != 1 {
					t.Error("expected the custom CA and one client certificate")
				}
			},
		},
		{name: "CA not PEM", change: func(s *models.PluginSettings) { s.TLSCACert = "nope" }, mode: TLSVerifyFull, want: "CA certificate must be", wantErr: true},
		{name: "cert without key", change: func(s *models.PluginSettings) { s.TLSClientCert = certPEM }, mode: TLSVerifyFull, want: "without a client key", wantErr: true},
		{name: "key without cert", change: func(s *models.PluginSettings) { s.SetSecrets(map[string]string{"tlsClientKey": keyPEM}) }, mode: TLSVerifyFull, want: "without a client certificate", wantErr: true},
		{name: "mismatched pair", change: func(s *models.PluginSettings) {
			s.SetSecrets(map[string]string{"tlsClientCert": certPEM, "tlsClientKey": otherKey})
		}, mode: TLSVerifyFull, want: "matching PEM-encoded pair", wantErr: true},
		{name: "pair from other PKI", change: func(s *models.PluginSettings) {
			s.SetSecrets(map[string]string{"tlsClientCert": otherCert, "tlsClientKey": otherKey})
		}, mode: TLSVerifyFull},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := valid()
			s.TLSMode = tt.mode
			tt.change(s)
			e, err := FromSettings(manifest.DriverPostgres, s)
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Fatalf("err = %v, want %q", err, tt.want)
				}
				if strings.Contains(err.Error(), "PRIVATE KEY") {
					t.Errorf("error leaks the key: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if e.TLS == nil || e.TLS.ServerName != "db.internal" || e.TLS.MinVersion != tls.VersionTLS12 || e.TLS.InsecureSkipVerify {
				t.Fatalf("unexpected TLS config %+v", e.TLS)
			}
			if tt.check != nil {
				tt.check(t, e.TLS)
			}
		})
	}
}

// testPKI makes a self-signed CA and a client certificate it signed, as PEM.
func testPKI(t *testing.T) (caPEM, certPEM, keyPEM string) {
	t.Helper()
	caKey := newKey(t)
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	clientKey := newKey(t)
	clientTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "reader"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientTemplate, caTemplate, &clientKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(clientKey)
	if err != nil {
		t.Fatal(err)
	}
	return encode("CERTIFICATE", caDER), encode("CERTIFICATE", clientDER), encode("EC PRIVATE KEY", keyDER)
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func encode(blockType string, der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}))
}
