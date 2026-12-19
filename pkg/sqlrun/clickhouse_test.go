package sqlrun

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/sqlconn"
)

func clickhouseEndpoint() *sqlconn.Endpoint {
	ep := postgresEndpoint()
	ep.Driver = manifest.DriverClickHouse
	ep.Port = 9440
	return ep
}

// The configuration comes from the endpoint only, over the native protocol,
// with the pool limits of every sql connection.
func TestClickHouseOptionsFromEndpoint(t *testing.T) {
	opts := clickhouseOptions(clickhouseEndpoint(), testOptions())

	if opts.Protocol != clickhouse.Native {
		t.Errorf("protocol = %v, want native (HTTP would follow the server's proxy variables)", opts.Protocol)
	}
	if len(opts.Addr) != 1 || opts.Addr[0] != "db.example.com:9440" {
		t.Errorf("addr = %v, want the endpoint's host and port only", opts.Addr)
	}
	if opts.Auth.Database != "metrics" || opts.Auth.Username != "reader" || opts.Auth.Password != "s3cret" {
		t.Errorf("auth = %+v, want the endpoint's", opts.Auth)
	}
	if opts.DialContext == nil {
		t.Error("no dialer: the driver would dial without the host policy")
	}
	if opts.TLS != nil {
		t.Error("the driver's own TLS is set; it is skipped with a dialer, so the dialer must do TLS")
	}
	if opts.MaxOpenConns != MaxOpenConns || opts.MaxIdleConns != MaxIdleConns || opts.ConnMaxLifetime != ConnMaxLifetime {
		t.Errorf("pool = %d open, %d idle, %v lifetime", opts.MaxOpenConns, opts.MaxIdleConns, opts.ConnMaxLifetime)
	}
	if opts.DialTimeout != maxConnectTimeout || opts.ReadTimeout != 30*time.Second+clickhouseReadGrace {
		t.Errorf("dial timeout %v, read timeout %v", opts.DialTimeout, opts.ReadTimeout)
	}
	if len(opts.Settings) != 0 || opts.HTTPProxyURL != nil || opts.GetJWT != nil || opts.Cluster.Secret != "" {
		t.Error("driver options beyond the endpoint are set")
	}
	if len(opts.ClientInfo.Products) != 1 || opts.ClientInfo.Products[0].Name != applicationName {
		t.Errorf("client info = %+v, want %q", opts.ClientInfo, applicationName)
	}
}

// tlsTestServer listens with a certificate for 127.0.0.1 and accepts one
// handshake; roots trusts its certificate.
func tlsTestServer(t *testing.T) (addr string, roots *x509.CertPool) {
	t.Helper()
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	roots = x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	return srv.Listener.Addr().String(), roots
}

func plainDial(ctx context.Context, network, addr string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, network, addr)
}

func TestClickHouseDialerVerifiesTLS(t *testing.T) {
	addr, roots := tlsTestServer(t)
	cases := []struct {
		name    string
		tls     *tls.Config
		wantErr string
	}{
		{"trusted certificate", &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: "127.0.0.1"}, ""},
		{"untrusted certificate", &tls.Config{MinVersion: tls.VersionTLS12, ServerName: "127.0.0.1"}, "TLS handshake"},
		{"wrong host name", &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: "db.invalid"}, "TLS handshake"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := clickhouseDialer{dial: plainDial, tls: c.tls, timeout: time.Second}
			conn, err := d.DialContext(context.Background(), addr)
			if c.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = conn.Close() }()
				if _, ok := conn.(*tls.Conn); !ok {
					t.Errorf("conn = %T, want a TLS connection", conn)
				}
				return
			}
			if err == nil {
				_ = conn.Close()
				t.Fatal("handshake succeeded")
			}
			if !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("err = %v, want %q", err, c.wantErr)
			}
		})
	}
}

func TestClickHouseDialerWithoutTLS(t *testing.T) {
	addr, _ := tlsTestServer(t)
	d := clickhouseDialer{dial: plainDial, timeout: time.Second}
	conn, err := d.DialContext(context.Background(), addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, ok := conn.(*tls.Conn); ok {
		t.Error("TLS was used although the connection disables it")
	}
}

// The dialer is the host policy's: its refusal comes back unchanged, and the
// TLS configuration is the endpoint's copy, not shared with it.
func TestClickHouseOptionsDialThroughPolicy(t *testing.T) {
	refused := errors.New("refused by the host policy")
	var dialed string
	opts := testOptions()
	opts.Dial = func(_ context.Context, network, addr string) (net.Conn, error) {
		dialed = network + " " + addr
		return nil, refused
	}
	ep := clickhouseEndpoint()
	chOpts := clickhouseOptions(ep, opts)
	if _, err := chOpts.DialContext(context.Background(), chOpts.Addr[0]); !errors.Is(err, refused) {
		t.Fatalf("err = %v, want the policy's refusal", err)
	}
	if dialed != "tcp db.example.com:9440" {
		t.Errorf("dialed %q, want the endpoint's address over tcp", dialed)
	}
}

func TestClickHouseStatementSettings(t *testing.T) {
	limits := Limits{Timeout: 2500 * time.Millisecond, RowLimit: 10}
	cases := []struct {
		name  string
		level uint8
		want  clickhouse.Settings
	}{
		{"profile allows writes", 0, clickhouse.Settings{"readonly": 1, "max_execution_time": int64(3)}},
		{"readonly profile allows no setting changes", 1, nil},
		{"readonly 2 profile can't be raised", 2, clickhouse.Settings{"max_execution_time": int64(3)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := clickhouseStatementSettings(c.level, limits)
			if len(got) != len(c.want) {
				t.Fatalf("settings = %v, want %v", got, c.want)
			}
			for k, v := range c.want {
				if got[k] != v {
					t.Errorf("%s = %v (%T), want %v (%T)", k, got[k], got[k], v, v)
				}
			}
		})
	}
}

func TestClickHouseSeconds(t *testing.T) {
	for in, want := range map[time.Duration]int64{
		300 * time.Millisecond:  1,
		time.Second:             1,
		1001 * time.Millisecond: 2,
		2 * time.Minute:         120,
	} {
		if got := clickhouseSeconds(in); got != want {
			t.Errorf("clickhouseSeconds(%v) = %d, want %d", in, got, want)
		}
	}
}

func TestClickHouseNullableOf(t *testing.T) {
	cases := []struct {
		dbType string
		types  []string
		want   bool
	}{
		{"Nullable(Int32)", []string{"Int32"}, true},
		{"Nullable(Int32)", []string{"Int64"}, false},
		{"Int32", []string{"Int32"}, false},
		{"Nullable(Int128)", []string{"Int8", "Int16"}, false},
		{"LowCardinality(Nullable(String))", []string{"String"}, true},
		{"Nullable(FixedString(16))", []string{"FixedString("}, true},
		{"Nullable(DateTime('UTC'))", []string{"DateTime", "DateTime("}, true},
		{"Nullable(DateTime64(3, 'UTC'))", []string{"DateTime("}, false},
		{"Nullable(DateTime64(3, 'UTC'))", []string{"DateTime64("}, true},
		{"Nullable(Date)", []string{"Date"}, true},
	}
	for _, c := range cases {
		if got := clickhouseNullableOf(c.dbType, c.types); got != c.want {
			t.Errorf("clickhouseNullableOf(%q, %v) = %v, want %v", c.dbType, c.types, got, c.want)
		}
	}
}

func TestNullToPointer(t *testing.T) {
	v, err := nullToPointer[int32](&sql.Null[int32]{V: 7, Valid: true})
	if err != nil || *(v.(*int32)) != 7 {
		t.Errorf("valid: %v, %v", v, err)
	}
	v, err = nullToPointer[int32](&sql.Null[int32]{})
	if err != nil || v.(*int32) != nil {
		t.Errorf("null: %v, %v", v, err)
	}
	if _, err := nullToPointer[int32]("7"); err == nil {
		t.Error("unexpected input accepted")
	}
}

// Every nullable converter declares the frame type of its Go type.
func TestClickHouseNullableConverterTypes(t *testing.T) {
	for _, c := range clickhouseConverters {
		if c.FrameConverter.FieldType == data.FieldTypeUnknown {
			t.Errorf("%s: unknown field type", c.Name)
		}
		if !c.FrameConverter.FieldType.Nullable() {
			t.Errorf("%s: field type %s is not nullable", c.Name, c.FrameConverter.FieldType)
		}
	}
}
