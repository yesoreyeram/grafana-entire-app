package models

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// PluginSettings are one datasource instance's settings.
//
// jsonData:       { manifest, authType, username, config: {key: value} }
// secureJsonData: { password, token, apiKey, "config.<key>" for secret fields }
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

	Password     string            `json:"-"`
	Token        string            `json:"-"`
	APIKey       string            `json:"-"`
	SecretConfig map[string]string `json:"-"`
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
	s.Password = source.DecryptedSecureJSONData["password"]
	s.Token = source.DecryptedSecureJSONData["token"]
	s.APIKey = source.DecryptedSecureJSONData["apiKey"]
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
	return &s, nil
}
