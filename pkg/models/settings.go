package models

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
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

	// PEM blocks for a sql connection's TLS (SQL-FR-02); the key is a secret.
	TLSCACert     string `json:"-"`
	TLSClientCert string `json:"-"`

	// The connection's credentials. Secret connection fields are read with
	// SecretField.
	Password     Credential `json:"-"`
	Token        Credential `json:"-"`
	APIKey       Credential `json:"-"`
	TLSClientKey Credential `json:"-"`
	secretFields map[string]Credential
}

// secretFieldPrefix starts the secureJsonData keys of secret connection fields.
const secretFieldPrefix = "config."

// SetSecrets replaces the connection's credentials and certificates with the
// ones in stored, keyed as in secureJsonData.
func (s *PluginSettings) SetSecrets(stored map[string]string) {
	credential := func(key string, kind credentialKind) Credential {
		return Credential{key: key, kind: kind, value: stored[key]}
	}
	s.Password = credential("password", kindPassword)
	s.Token = credential("token", kindToken)
	s.APIKey = credential("apiKey", kindAPIKey)
	s.TLSClientKey = credential("tlsClientKey", kindClientKey)
	s.TLSCACert = stored["tlsCACert"]
	s.TLSClientCert = stored["tlsClientCert"]
	s.secretFields = map[string]Credential{}
	for key := range stored {
		if field, ok := strings.CutPrefix(key, secretFieldPrefix); ok {
			s.secretFields[field] = credential(key, kindField)
		}
	}
}

// SecretField is the secret stored for a connection field; one that isn't
// stored is not Present.
func (s *PluginSettings) SecretField(key string) Credential {
	if c, ok := s.secretFields[key]; ok {
		return c
	}
	return Credential{key: secretFieldPrefix + key, kind: kindField}
}

// RedactionValues lists everything that must not leave the connection: its
// stored secrets, and the forms the plugin sends them in that don't contain
// them verbatim. It is for finding them in text, never for sending; a lint
// test lets only the redaction code call it.
func (s *PluginSettings) RedactionValues() []string {
	out := []string{s.APIKey.value, s.Token.value, s.Password.value, s.TLSClientKey.value}
	for _, c := range s.secretFields {
		out = append(out, c.value)
	}
	if s.Password.Present() {
		// Without its padding, the Basic credential decodes to the same
		// username and password.
		basic := BasicCredential(s.Username, s.Password.value)
		out = append(out, basic, strings.TrimRight(basic, "="))
	}
	return slices.DeleteFunc(out, func(v string) bool { return v == "" })
}

// BasicCredential is the value of a Basic Authorization header after "Basic ".
func BasicCredential(username, password string) string {
	return base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
}

// LoadPluginSettings reads the settings Grafana sends with each request.
func LoadPluginSettings(source backend.DataSourceInstanceSettings) (*PluginSettings, error) {
	s := PluginSettings{}
	if len(source.JSONData) > 0 {
		if err := json.Unmarshal(source.JSONData, &s); err != nil {
			return nil, fmt.Errorf("could not read datasource settings: %w", err)
		}
	}
	s.URL = source.URL
	s.SetSecrets(source.DecryptedSecureJSONData)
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
