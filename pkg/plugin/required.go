package plugin

import (
	"fmt"

	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// checkRequiredFields reports the first required connection field with no value
// and no default (MAN-FR-03). It runs before every request, so a connection
// saved through the API without the field fails with a clear message instead
// of calling a half-built URL.
func checkRequiredFields(m *manifest.Manifest, v vars) error {
	for i := range m.Connection.Fields {
		f := &m.Connection.Fields[i]
		if !f.Required || v.lookup("config."+f.Key) != "" {
			continue
		}
		if f.Type == manifest.InputSecret && stringify(v.settings.Config[f.Key]) != "" {
			return fmt.Errorf("connection field %q is a secret: its value in readable settings (jsonData.config) is ignored; enter it again in this connection's settings", labelOf(f))
		}
		return fmt.Errorf("connection field %q is required: set it in this connection's settings", labelOf(f))
	}
	return nil
}

// checkRequiredParams reports the first required query param that is empty
// after defaults are applied (MAN-FR-07). Empty text and empty lists count as missing.
func checkRequiredParams(qt *manifest.QueryType, params map[string]any) error {
	for i := range qt.Params {
		p := &qt.Params[i]
		if p.Required && stringify(params[p.Key]) == "" {
			return fmt.Errorf("query %q: param %q is required", qt.ID, labelOf(p))
		}
	}
	return nil
}

func labelOf(in *manifest.Input) string {
	if in.Label != "" {
		return in.Label
	}
	return in.Key
}
