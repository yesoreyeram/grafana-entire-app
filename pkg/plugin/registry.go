package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// AppID is the plugin whose settings hold the manifest registry.
const AppID = "yesoreyeram-entire-app"

// ManifestSource resolves a manifest reference ("name@version").
type ManifestSource interface {
	Resolve(ctx context.Context, ref string) (*manifest.Manifest, error)
}

var refPattern = regexp.MustCompile(`^(.+)@(\d+)$`)

// ParseRef splits "name@version".
func ParseRef(ref string) (string, int, error) {
	m := refPattern.FindStringSubmatch(strings.TrimSpace(ref))
	if m == nil {
		return "", 0, fmt.Errorf("this connection has no manifest version selected: pick one in its settings")
	}
	v, _ := strconv.Atoi(m[2])
	return m[1], v, nil
}

// registryDoc is the part of the app's settings this backend reads.
type registryDoc struct {
	JSONData struct {
		Registry struct {
			Manifests map[string]struct {
				Versions []struct {
					Version  int             `json:"version"`
					Manifest json.RawMessage `json:"manifest"`
				} `json:"versions"`
			} `json:"manifests"`
		} `json:"registry"`
	} `json:"jsonData"`
}

// grafanaRegistry reads the registry from the app's settings through the Grafana
// API, using the service account Grafana creates for this plugin (plugin.json "iam").
// Published versions never change, so a resolved version is cached for good.
type grafanaRegistry struct {
	client *http.Client
	mu     sync.Mutex
	cache  map[string]*manifest.Manifest
}

func newGrafanaRegistry() *grafanaRegistry {
	return &grafanaRegistry{client: &http.Client{Timeout: 10 * time.Second}, cache: map[string]*manifest.Manifest{}}
}

func (r *grafanaRegistry) Resolve(ctx context.Context, ref string) (*manifest.Manifest, error) {
	name, version, err := ParseRef(ref)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	m, ok := r.cache[ref]
	r.mu.Unlock()
	if ok {
		return m, nil
	}

	cfg := backend.GrafanaConfigFromContext(ctx)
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
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("reading the manifest registry: Grafana returned %d", resp.StatusCode)
	}
	var doc registryDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("reading the manifest registry: %w", err)
	}
	entry, ok := doc.JSONData.Registry.Manifests[name]
	if !ok {
		return nil, fmt.Errorf("manifest %q is not in the registry", name)
	}
	for _, v := range entry.Versions {
		if v.Version == version {
			m, err := manifest.Parse(string(v.Manifest))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", ref, err)
			}
			if m.Name == "" {
				m.Name = name
			}
			r.mu.Lock()
			r.cache[ref] = m
			r.mu.Unlock()
			return m, nil
		}
	}
	return nil, fmt.Errorf("manifest %q has no version %d", name, version)
}
