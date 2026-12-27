package models

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// PluginSettings are one datasource instance's settings.
//
// jsonData: manifest, authType, username, config ({key: value}), timeout,
// responseLimitMiB, host, port, database, tlsMode, rowLimit.
//
// secureJsonData: password, token, apiKey, "config.<key>" for secret fields,
// tlsCACert, tlsClientCert, tlsClientKey.
//
// host, port, database and the TLS settings are used by sql connections only
// (SQL-FR-02); pkg/sqlconn validates them against the manifest's driver.
//
// manifest is the name of a manifest in the Entire app's registry. Connections
// always run its published definition; the manifest itself is not stored here.
type PluginSettings struct {
	URL         string         `json:"-"`
	AuthType    string         `json:"authType"` // none, basic, bearer, apiKey
	Manifest    string         `json:"manifest"`
	ManifestRef string         `json:"manifestRef"` // older builds: "name@version"
	Username    string         `json:"username"`
	Config      map[string]any `json:"config"`
	// Timeout is the request timeout in seconds; 0 means the default (HTTP-NFR-01).
	Timeout float64 `json:"timeout"`
	// ResponseLimitMiB caps response bodies below the 20 MiB default (HTTP-NFR-02).
	ResponseLimitMiB float64 `json:"responseLimitMiB"`

	// Host, Port, Database and TLSMode locate a sql connection's database (SQL-FR-02).
	Host     string  `json:"host"`
	Port     float64 `json:"port"`
	Database string  `json:"database"`
	TLSMode  string  `json:"tlsMode"`
	// RowLimitSetting caps the rows a sql query returns; 0 means the default
	// (SQL-NFR-02). Read it through RowLimit.
	RowLimitSetting float64 `json:"rowLimit"`

	Password     string            `json:"-"`
	Token        string            `json:"-"`
	APIKey       string            `json:"-"`
	SecretConfig map[string]string `json:"-"`
	// PEM blocks for a sql connection's TLS (SQL-FR-02); the key is a secret.
	TLSCACert     string `json:"-"`
	TLSClientCert string `json:"-"`
	TLSClientKey  string `json:"-"`
}

// HasSecret reports whether the connection holds a secret for a connection
// field, without handing out its value.
func (s *PluginSettings) HasSecret(key string) bool { return s.SecretConfig[key] != "" }

// LoadPluginSettings reads the settings Grafana sends with each request.
func LoadPluginSettings(source backend.DataSourceInstanceSettings) (*PluginSettings, error) {
	s := PluginSettings{}
	if len(source.JSONData) > 0 {
		if err := json.Unmarshal(source.JSONData, &s); err != nil {
			return nil, fmt.Errorf("could not read datasource settings: %w", err)
		}
	}
	s.URL = source.URL
	s.Password = source.DecryptedSecureJSONData["password"]
	s.Token = source.DecryptedSecureJSONData["token"]
	s.APIKey = source.DecryptedSecureJSONData["apiKey"]
	s.TLSCACert = source.DecryptedSecureJSONData["tlsCACert"]
	s.TLSClientCert = source.DecryptedSecureJSONData["tlsClientCert"]
	s.TLSClientKey = source.DecryptedSecureJSONData["tlsClientKey"]
	s.SecretConfig = map[string]string{}
	for k, v := range source.DecryptedSecureJSONData {
		if key, ok := strings.CutPrefix(k, "config."); ok {
			s.SecretConfig[key] = v
		}
	}
	if s.Manifest == "" {
		s.Manifest = s.ManifestRef
	}
	if s.AuthType == "" {
		s.AuthType = "none"
	}
	if err := s.validateLimits(); err != nil {
		return nil, fmt.Errorf("invalid connection settings: %w", err)
	}
	return &s, nil
}
