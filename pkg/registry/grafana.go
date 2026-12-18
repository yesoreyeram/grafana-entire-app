package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/config"
)

// AppID is the plugin whose settings hold the registry.
const AppID = "yesoreyeram-entire-app"

// DatasourceType is the plugin type of connections.
const DatasourceType = "yesoreyeram-entire-datasource"

// maxAPIBytes bounds what is read from a Grafana API response. The settings
// size budget is 4 MiB (REG-NFR-01); the rest is headroom.
const maxAPIBytes = 8 << 20

// Settings is the part of the app's plugin settings a registry write touches.
// JSONData keeps every key, so keys other than "registry" survive a write.
type Settings struct {
	Enabled  bool                       `json:"enabled"`
	JSONData map[string]json.RawMessage `json:"jsonData"`
}

// Connection is a datasource that uses a manifest.
type Connection struct {
	UID  string `json:"uid"`
	Name string `json:"name"`
}

// GrafanaAPI reads and writes the registry and lists connections through the
// Grafana HTTP API, as the service account Grafana creates for the app
// (plugin.json "iam"). Its permissions are the app's least privilege:
// plugins:write on this app only and datasources:read.
type GrafanaAPI struct {
	Client *http.Client
}

// NewGrafanaAPI returns a client with a request timeout.
func NewGrafanaAPI() *GrafanaAPI {
	return &GrafanaAPI{Client: &http.Client{Timeout: 10 * time.Second}}
}

const settingsPath = "/api/plugins/" + AppID + "/settings"

// LoadSettings reads the app's settings.
func (g *GrafanaAPI) LoadSettings(ctx context.Context) (*Settings, error) {
	var s Settings
	if err := g.do(ctx, http.MethodGet, settingsPath, nil, &s); err != nil {
		return nil, fmt.Errorf("reading the registry: %w", err)
	}
	if s.JSONData == nil {
		s.JSONData = map[string]json.RawMessage{}
	}
	return &s, nil
}

// SaveSettings writes the app's settings.
func (g *GrafanaAPI) SaveSettings(ctx context.Context, s *Settings) error {
	if err := g.do(ctx, http.MethodPost, settingsPath, s, nil); err != nil {
		return fmt.Errorf("saving the registry: %w", err)
	}
	return nil
}

// ConnectionsUsing lists the connections whose manifest is name. Older
// connections stored "name@version" in manifestRef.
func (g *GrafanaAPI) ConnectionsUsing(ctx context.Context, name string) ([]Connection, error) {
	var all []struct {
		UID      string `json:"uid"`
		Name     string `json:"name"`
		Type     string `json:"type"`
		JSONData struct {
			Manifest    string `json:"manifest"`
			ManifestRef string `json:"manifestRef"`
		} `json:"jsonData"`
	}
	if err := g.do(ctx, http.MethodGet, "/api/datasources", nil, &all); err != nil {
		return nil, fmt.Errorf("listing connections: %w", err)
	}
	var used []Connection
	for _, d := range all {
		if d.Type == DatasourceType && manifestName(d.JSONData.Manifest, d.JSONData.ManifestRef) == name {
			used = append(used, Connection{UID: d.UID, Name: d.Name})
		}
	}
	return used, nil
}

func manifestName(manifest, ref string) string {
	if manifest != "" {
		return manifest
	}
	if i := strings.LastIndex(ref, "@"); i > 0 {
		return ref[:i]
	}
	return ref
}

// errNoServiceAccount explains the Grafana configuration the app needs.
var errNoServiceAccount = errors.New("this plugin has no service account token: enable the " +
	"externalServiceAccounts feature toggle and auth.managed_service_accounts_enabled")

func (g *GrafanaAPI) do(ctx context.Context, method, path string, in, out any) error {
	cfg := config.GrafanaConfigFromContext(ctx)
	appURL, err := cfg.AppURL()
	if err != nil {
		return err
	}
	token, err := cfg.PluginAppClientSecret()
	if err != nil || token == "" {
		return errNoServiceAccount
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(appURL, "/")+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxAPIBytes {
		return fmt.Errorf("grafana returned more than %d MiB", maxAPIBytes>>20)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("grafana returned %d", resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}
