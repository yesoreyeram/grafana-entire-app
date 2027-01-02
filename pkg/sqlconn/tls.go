package sqlconn

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"

	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

// tlsConfigFor builds the TLS configuration for a connection's TLS mode.
// verify-full (the default) checks the server certificate against the
// custom CA when one is set, or the system roots, and the host name; a
// client certificate is presented when one is set. There is deliberately no
// mode that encrypts without verifying: it would let anyone on the path
// read the credentials.
func tlsConfigFor(s *models.PluginSettings) (*tls.Config, error) {
	switch s.TLSMode {
	case "", TLSVerifyFull:
		return verifyFullConfig(s)
	case TLSDisable:
		if s.TLSCACert != "" || s.TLSClientCert != "" || s.TLSClientKey.Present() {
			return nil, errors.New("TLS is disabled but a CA or client certificate is set: choose verify-full or remove the certificates")
		}
		return nil, nil
	default:
		return nil, fmt.Errorf("tls mode must be %s or %s, not %q", TLSVerifyFull, TLSDisable, s.TLSMode)
	}
}

func verifyFullConfig(s *models.PluginSettings) (*tls.Config, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: s.Host}
	if s.TLSCACert != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(s.TLSCACert)) {
			return nil, errors.New("CA certificate must be one or more PEM-encoded certificates")
		}
		cfg.RootCAs = pool
	}
	clientKey, err := s.TLSClientKey.Use(&models.UsedSet{}, models.PositionTLSClientAuth)
	if err != nil {
		return nil, err
	}
	cert, err := clientCertificate(s.TLSClientCert, clientKey)
	if err != nil {
		return nil, err
	}
	if cert != nil {
		cfg.Certificates = []tls.Certificate{*cert}
	}
	return cfg, nil
}

// clientCertificate parses the optional client certificate and key; both or
// neither must be set. Parse errors are reported without the PEM contents.
func clientCertificate(certPEM, keyPEM string) (*tls.Certificate, error) {
	switch {
	case certPEM == "" && keyPEM == "":
		return nil, nil
	case certPEM == "":
		return nil, errors.New("client key is set without a client certificate: set both or neither")
	case keyPEM == "":
		return nil, errors.New("client certificate is set without a client key: set both or neither")
	}
	cert, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		return nil, fmt.Errorf("client certificate and key must be a matching PEM-encoded pair: %w", err)
	}
	return &cert, nil
}
