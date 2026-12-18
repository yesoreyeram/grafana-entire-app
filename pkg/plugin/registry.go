package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/config"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/registry"
)

// AppID is the plugin whose settings hold the manifest registry.
const AppID = registry.AppID

// cacheTTL bounds how long a published manifest is reused before the registry
// is read again. Manifests are live (not versioned), so edits reach every
// connection within this window.
const cacheTTL = 30 * time.Second

// staleTTL bounds how long the last good copy of a published manifest is
// served while the registry can't be read (REG-NFR-03). Past it, queries fail
// rather than run a definition that may have been changed or withdrawn.
const staleTTL = 10 * time.Minute

// retryBackoff spaces out registry reads while serving a stale copy, so an
// unreachable Grafana API doesn't add its timeout to every query.
const retryBackoff = 10 * time.Second

// warnLogger is the part of the SDK logger the registry needs.
type warnLogger interface {
	Warn(msg string, args ...any)
}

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
	fetched time.Time // when the registry was last read successfully for this manifest
	retryAt time.Time // no registry read before this time while serving a stale copy
}

// grafanaRegistry reads the registry from the app's settings through the Grafana
// API, using the service account Grafana creates for this plugin (plugin.json "iam").
type grafanaRegistry struct {
	client *http.Client
	logger warnLogger
	mu     sync.Mutex
	cache  map[string]cached
	now    func() time.Time
}

func newGrafanaRegistry() *grafanaRegistry {
	return &grafanaRegistry{
		client: &http.Client{Timeout: 10 * time.Second},
		logger: log.DefaultLogger,
		cache:  map[string]cached{},
		now:    time.Now,
	}
}

func (r *grafanaRegistry) Resolve(ctx context.Context, name string, draft bool) (*manifest.Manifest, error) {
	name, err := NameFromSettings(name)
	if err != nil {
		return nil, err
	}
	if draft {
		return r.resolveFresh(ctx, name, true)
	}
	r.mu.Lock()
	c, ok := r.cache[name]
	r.mu.Unlock()
	now := r.now()
	if ok && (now.Sub(c.fetched) < cacheTTL || (now.Before(c.retryAt) && now.Sub(c.fetched) < staleTTL)) {
		return c.m, nil
	}
	m, err := r.resolveFresh(ctx, name, false)
	if err == nil {
		r.store(name, cached{m: m, fetched: now})
		return m, nil
	}
	if ok && isReadFailure(err) && now.Sub(c.fetched) < staleTTL {
		r.logger.Warn("Manifest registry unreadable; serving the last good copy",
			"manifest", name, "ageSeconds", int(now.Sub(c.fetched).Seconds()), "error", err.Error())
		r.store(name, cached{m: c.m, fetched: c.fetched, retryAt: now.Add(retryBackoff)})
		return c.m, nil
	}
	return nil, err
}

func (r *grafanaRegistry) store(name string, c cached) {
	r.mu.Lock()
	r.cache[name] = c
	r.mu.Unlock()
}

// registryReadError marks a failure to read the registry itself, as opposed to
// a registry that was read but has no usable manifest under the name. Only
// read failures fall back to the last good copy.
type registryReadError struct{ err error }

func (e *registryReadError) Error() string { return e.err.Error() }
func (e *registryReadError) Unwrap() error { return e.err }

func isReadFailure(err error) bool {
	var re *registryReadError
	return errors.As(err, &re)
}

// resolveFresh reads the registry and parses the named manifest, without the cache.
func (r *grafanaRegistry) resolveFresh(ctx context.Context, name string, draft bool) (*manifest.Manifest, error) {
	doc, err := r.fetch(ctx)
	if err != nil {
		return nil, &registryReadError{err: err}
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
