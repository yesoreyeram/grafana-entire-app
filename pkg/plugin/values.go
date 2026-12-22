package plugin

import (
	"fmt"
	"slices"

	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// checkConnectionFields runs before a connection's request or statement is
// built, and in Save & test: every required field has a value (MAN-FR-03) and
// every value fits its field's type (MAN-FR-19). Secrets are only checked
// for presence, and their values never reach an error.
func checkConnectionFields(m *manifest.Manifest, v vars) error {
	if err := checkRequiredFields(m, v); err != nil {
		return err
	}
	return checkFieldValues(m, v)
}

// checkFieldValues reports the first connection field whose value, or
// default, doesn't fit its type (MAN-FR-19). A connection can be saved
// through the API, and a manifest can drop an option a connection still uses,
// so the editor's input types are not enough. A field that used to be secret
// still holds its secret, so an error about that value never quotes it, not
// even shortened, which redaction would miss (AUTH-NFR-09).
func checkFieldValues(m *manifest.Manifest, v vars) error {
	for i := range m.Connection.Fields {
		f := &m.Connection.Fields[i]
		if f.Type == manifest.InputSecret {
			continue
		}
		if err := f.CheckValue(v.configValue(f.Key), true); err != nil {
			if v.settings.SecretConfig[f.Key] != "" {
				return savedSecretError(f)
			}
			return fmt.Errorf("connection field %q %w: change it in this connection's settings", labelOf(f), err)
		}
	}
	return nil
}

// savedSecretError refuses the secret that a connection still holds for a
// field the manifest no longer declares secret.
func savedSecretError(f *manifest.Input) error {
	return fmt.Errorf("connection field %q still has a value saved as a secret, which doesn't fit its type %s: "+
		"declare the field secret in the manifest again, or remove %q from the connection's secureJsonData",
		labelOf(f), f.TypeOrDefault(), "config."+f.Key)
}

// checkParamValues reports the first query param whose value, after
// defaults, doesn't fit its type (MAN-FR-19). Panels, alert rules, recorded
// queries and API calls all arrive here, so the query editor's checks are
// only a convenience. Params listed in fromVariables took their value from a
// dashboard variable: they skip the options check, not the number check.
func checkParamValues(qt *manifest.QueryType, params map[string]any, fromVariables []string) error {
	for i := range qt.Params {
		p := &qt.Params[i]
		checkOptions := !slices.Contains(fromVariables, p.Key)
		if err := p.CheckValue(params[p.Key], checkOptions); err != nil {
			return fmt.Errorf("query %q: param %q %w", qt.ID, labelOf(p), err)
		}
	}
	return nil
}
