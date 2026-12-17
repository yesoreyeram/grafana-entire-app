package models

import (
	"encoding/json"
	"fmt"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// PluginSettings are the per-instance settings: the endpoint, the auth mode and
// the definition the instance runs. Secrets live in secureJsonData only.
type PluginSettings struct {
	URL          string `json:"-"`
	Definition   string `json:"definition"`
	AuthMode     string `json:"authMode"`     // none, bearer, apiKeyHeader
	APIKeyHeader string `json:"apiKeyHeader"` // header name for apiKeyHeader
	Token        string `json:"-"`
}

// LoadPluginSettings reads instance settings sent by Grafana.
func LoadPluginSettings(source backend.DataSourceInstanceSettings) (*PluginSettings, error) {
	settings := PluginSettings{}
	if len(source.JSONData) > 0 {
		if err := json.Unmarshal(source.JSONData, &settings); err != nil {
			return nil, fmt.Errorf("could not read datasource settings: %w", err)
		}
	}
	settings.URL = source.URL
	settings.Token = source.DecryptedSecureJSONData["token"]
	if settings.AuthMode == "" {
		settings.AuthMode = "none"
	}
	return &settings, nil
}
