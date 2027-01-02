package plugin

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

// errSecretPosition marks a request refused because its manifest puts a secret
// in a position it doesn't declare (AUTH-FR-11).
var errSecretPosition = errors.New("secret_position_refused")

// configValue is a connection field's value for one position of the request:
// the secret, the stored value or the manifest's default; nil when none is
// set. It is the one accessor every substitution path uses (URL, headers,
// JSON body and SQL binds).
//
// A field the manifest declares secret is read only from secureJsonData
// (AUTH-FR-03): a value under its key in jsonData.config is readable by
// everyone who can read the datasource, so it is never sent, and a secret has
// no default. A secret saved for a field that is no longer declared secret is
// never sent either: it has no declared position.
func (v vars) configValue(key string, pos manifest.Position) (any, error) {
	if !v.secretField(key) {
		return v.plainValue(key), nil
	}
	s, err := v.secret(key, pos)
	if err != nil || s == "" {
		return nil, err
	}
	return s, nil
}

// secret returns a secret connection field's value for one position, or an
// error when the manifest doesn't place it there (AUTH-FR-11). Reading it is
// noted, so the request follows no redirect (AUTH-SEC-08).
func (v vars) secret(key string, pos manifest.Position) (string, error) {
	if err := v.manifest.CheckSecretPosition(key, pos); err != nil {
		return "", fmt.Errorf("%w: %w", errSecretPosition, err)
	}
	return v.settings.SecretField(key).Use(v.used, credentialPosition(pos))
}

// credentialPosition names a request position the way credentials know it. The
// base URL and the path have no name there, so Use refuses them.
func credentialPosition(pos manifest.Position) models.CredentialPosition {
	switch pos.Kind {
	case manifest.PositionHeader:
		return models.HeaderPosition(pos.Name)
	case manifest.PositionQuery:
		return models.QueryPosition(pos.Name)
	case manifest.PositionBody:
		return models.PositionBody
	case manifest.PositionSQL:
		return models.PositionSQL
	default:
		return models.CredentialPosition(pos.String())
	}
}

// plainValue is the value of a field that isn't secret: the one in readable
// settings or the manifest's default; nil when neither is set.
func (v vars) plainValue(key string) any {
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

// hasField reports whether a connection field has a value, without reading a
// secret's.
func (v vars) hasField(f *manifest.Input) bool {
	return v.settings.SecretField(f.Key).Present() || (f.Type != manifest.InputSecret && v.plainValue(f.Key) != nil)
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
		if f.Type != manifest.InputSecret || s.SecretField(f.Key).Present() {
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
