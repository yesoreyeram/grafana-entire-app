package plugin

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

// configValue is a connection field's value: the secret, the stored value or
// the manifest's default, in that order; nil when none is set. It is the one
// accessor every substitution path uses (URL, headers, JSON body, SQL binds
// and the required-field check).
//
// A field the manifest declares secret is read only from secureJsonData
// (AUTH-FR-03): a value under its key in jsonData.config is readable by
// everyone who can read the datasource, so it is never sent, and a secret has
// no default.
func (v vars) configValue(key string) any {
	if s := v.settings.SecretConfig[key]; s != "" {
		return s
	}
	if v.secretField(key) {
		return nil
	}
	if x := v.settings.Config[key]; stringify(x) != "" {
		return x
	}
	if v.manifest != nil {
		if s := v.manifest.FieldDefault(key); s != "" {
			return s
		}
	}
	return nil
}

// secretField reports whether the manifest declares the connection field
// secret.
func (v vars) secretField(key string) bool {
	return inputType(v.connectionFields(), key) == manifest.InputSecret
}

// ignoredSecretFields lists, sorted, the keys of the manifest's secret
// connection fields whose only value is in jsonData.config. The runtime
// ignores those values (AUTH-FR-03); the user has to enter them again in the
// connection's settings.
func ignoredSecretFields(m *manifest.Manifest, s *models.PluginSettings) []string {
	if m == nil || s == nil {
		return nil
	}
	var keys []string
	for _, f := range m.Connection.Fields {
		if f.Type != manifest.InputSecret || s.SecretConfig[f.Key] != "" {
			continue
		}
		if stringify(s.Config[f.Key]) != "" {
			keys = append(keys, f.Key)
		}
	}
	sort.Strings(keys)
	return keys
}

// noteIgnoredSecrets logs each secret field whose value was ignored, once per
// connection instance and by key only: the value is never logged. A settings
// change replaces the instance, so a fixed connection stops logging. It
// returns the ignored keys for Save & test to report.
func (d *Datasource) noteIgnoredSecrets(ctx context.Context, m *manifest.Manifest) []string {
	keys := ignoredSecretFields(m, d.settings)
	for _, key := range keys {
		if _, seen := d.ignoredSecrets.LoadOrStore(key, struct{}{}); seen {
			continue
		}
		d.log(ctx).Warn("Secret connection field has a value in jsonData.config, which is ignored; enter it in the connection's settings",
			"datasourceUid", d.uid, "manifest", m.Name, "field", key)
	}
	return keys
}

// ignoredSecretsWarning is added to a passing Save & test of a connection
// whose secret fields hold readable values that the runtime ignores.
func ignoredSecretsWarning(keys []string) string {
	return fmt.Sprintf("Warning: the secret connection field(s) %s have a value in readable settings (jsonData.config), "+
		"which is ignored and not sent; enter them again in this connection's settings.", strings.Join(keys, ", "))
}

// warnIgnoredSecrets adds the ignored secret fields to a passing health check.
func warnIgnoredSecrets(res *backend.CheckHealthResult, keys []string) {
	if res != nil && res.Status == backend.HealthStatusOk && len(keys) > 0 {
		res.Message += " " + ignoredSecretsWarning(keys)
	}
}
