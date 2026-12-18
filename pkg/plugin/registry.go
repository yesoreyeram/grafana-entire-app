package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/config"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// AppID is the plugin whose settings hold the manifest registry.
const AppID = "yesoreyeram-entire-app"

// cacheTTL bounds how long a published manifest is reused before the registry
// is read again. Manifests are live (not versioned), so edits reach every
// connection within this window.
const cacheTTL = 30 * time.Second

// ManifestSource resolves a manifest by name: the published definition, or
// the unpublished draft when testing from the manifest editor.
type ManifestSource interface {
	Resolve(ctx context.Context, name string, draft bool) (*manifest.Manifest, error)
}

// NameFromSettings returns the manifest name a connection uses. Older
// connections stored "name@version"; the version part is ignored.
func NameFromSettings(name string) (string, error) {
	name = strings.TrimSpace(name)
	if i := strings.LastIndex(name, "@"); i > 0 {
		name = name[:i]
	}
	if name == "" {
		return "", fmt.Errorf("this connection has no manifest: pick one in its settings")
	}
	return name, nil
}

type registryEntry struct {
	Current *struct {
		Manifest json.RawMessage `json:"manifest"`
		Revision int             `json:"revision"`
	} `json:"current"`
	Draft *struct {
		Manifest json.RawMessage `json:"manifest"`
	} `json:"draft"`
	// Versions is the format of earlier builds; the last version is treated as published.
	Versions []struct {
		Manifest json.RawMessage `json:"manifest"`
	} `json:"versions"`
}

type registryDoc struct {
	JSONData struct {
		Registry struct {
			Manifests map[string]registryEntry `json:"manifests"`
		} `json:"registry"`
	} `json:"jsonData"`
}

type cached struct {
	m       *manifest.Manifest
	fetched time.Time
}

// grafanaRegistry reads the registry from the app's settings through the Grafana
// API, using the service account Grafana creates for this plugin (plugin.json "iam").
type grafanaRegistry struct {
	client *http.Client
	mu     sync.Mutex
	cache  map[string]cached
	now    func() time.Time
}

func newGrafanaRegistry() *grafanaRegistry {
	return &grafanaRegistry{client: &http.Client{Timeout: 10 * time.Second}, cache: map[string]cached{}, now: time.Now}
}

func (r *grafanaRegistry) Resolve(ctx context.Context, name string, draft bool) (*manifest.Manifest, error) {
	name, err := NameFromSettings(name)
	if err != nil {
		return nil, err
	}
	if !draft {
		r.mu.Lock()
		c, ok := r.cache[name]
		r.mu.Unlock()
		if ok && r.now().Sub(c.fetched) < cacheTTL {
			return c.m, nil
		}
	}

	doc, err := r.fetch(ctx)
	if err != nil {
		return nil, err
	}
	entry, ok := doc.JSONData.Registry.Manifests[name]
	if !ok {
		return nil, fmt.Errorf("manifest %q is not in the registry", name)
	}
	raw := json.RawMessage(nil)
	switch {
	case draft && entry.Draft != nil:
		raw = entry.Draft.Manifest
	case entry.Current != nil:
		raw = entry.Current.Manifest
	case len(entry.Versions) > 0:
		raw = entry.Versions[len(entry.Versions)-1].Manifest
	default:
		return nil, fmt.Errorf("manifest %q has not been published yet", name)
	}
	m, err := manifest.Parse(string(raw))
	if err != nil {
		return nil, fmt.Errorf("manifest %q: %w", name, err)
	}
	if m.Name == "" {
		m.Name = name
	}
	if !draft {
		r.mu.Lock()
		r.cache[name] = cached{m: m, fetched: r.now()}
		r.mu.Unlock()
	}
	return m, nil
}

func (r *grafanaRegistry) fetch(ctx context.Context) (*registryDoc, error) {
	cfg := config.GrafanaConfigFromContext(ctx)
	appURL, err := cfg.AppURL()
	if err != nil {
		return nil, fmt.Errorf("cannot reach the manifest registry: %w", err)
	}
	token, err := cfg.PluginAppClientSecret()
	if err != nil || token == "" {
		return nil, fmt.Errorf("cannot read the manifest registry: this plugin has no service account token. " +
			"Enable the externalServiceAccounts feature toggle and auth.managed_service_accounts_enabled")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(appURL, "/")+"/api/plugins/"+AppID+"/settings", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reading the manifest registry: %w", err)
	}
	defer resp.Body.Close()
	body, err := readBody(resp.Body, maxResponseBytes)
	if err != nil {
		return nil, fmt.Errorf("reading the manifest registry: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("reading the manifest registry: Grafana returned %d", resp.StatusCode)
	}
	var doc registryDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("reading the manifest registry: %w", err)
	}
	return &doc, nil
}
