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
// can still hold only its secret: that value is never sent (AUTH-FR-11), and
// the request is refused rather than run with the default instead. The error
// doesn't quote the secret, not even shortened, which redaction would miss
// (AUTH-NFR-09).
func checkFieldValues(m *manifest.Manifest, v vars) error {
	for i := range m.Connection.Fields {
		f := &m.Connection.Fields[i]
		if f.Type == manifest.InputSecret {
			continue
		}
		if v.settings.SecretField(f.Key).Present() && stringify(v.settings.Config[f.Key]) == "" {
			return savedSecretError(f)
		}
		if err := f.CheckValue(v.plainValue(f.Key), true); err != nil {
			return fmt.Errorf("connection field %q %w: change it in this connection's settings", labelOf(f), err)
		}
	}
	return nil
}

// savedSecretError refuses the secret that a connection still holds for a
// field the manifest no longer declares secret.
func savedSecretError(f *manifest.Input) error {
	return fmt.Errorf("connection field %q still has a value saved as a secret, which is not sent because the manifest "+
		"no longer declares the field secret: enter the value again in this connection's settings", labelOf(f))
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
