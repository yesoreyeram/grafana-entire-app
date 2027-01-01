package plugin

import (
	"context"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/instancemgmt"
)

// savedConnection is a connection as Grafana sends it, with its maps and
// slices allocated anew as on every request.
func savedConnection(change func(*backend.DataSourceInstanceSettings)) backend.PluginContext {
	s := &backend.DataSourceInstanceSettings{
		ID:                      1,
		UID:                     "orders",
		URL:                     "https://api.example.com",
		JSONData:                []byte(`{"manifest":"orders","authType":"bearer"}`),
		DecryptedSecureJSONData: map[string]string{"token": "old-token"},
		Updated:                 time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC),
	}
	if change != nil {
		change(s)
	}
	return backend.PluginContext{Namespace: "default", DataSourceInstanceSettings: s}
}

// countingManager is an instance manager whose instances are the settings they
// were built from.
func countingManager(built *int) instancemgmt.InstanceManager {
	return NewInstanceManager(func(_ context.Context, s backend.DataSourceInstanceSettings) (instancemgmt.Instance, error) {
		*built++
		return s, nil
	})
}

// Grafana keeps the time of change in whole seconds, so these changes carry
// the same time as the version the connection was built from (AUTH-NFR-10).
func TestConnectionIsReplacedWhenSettingsChangeWithinASecond(t *testing.T) {
	cases := map[string]struct {
		change func(*backend.DataSourceInstanceSettings)
		want   int
	}{
		"nothing changed": {nil, 1},
		"secret replaced": {func(s *backend.DataSourceInstanceSettings) { s.DecryptedSecureJSONData["token"] = "new-token" }, 2},
		"secret removed":  {func(s *backend.DataSourceInstanceSettings) { delete(s.DecryptedSecureJSONData, "token") }, 2},
		"URL":             {func(s *backend.DataSourceInstanceSettings) { s.URL = "https://other.example.com" }, 2},
		"options":         {func(s *backend.DataSourceInstanceSettings) { s.JSONData = []byte(`{"manifest":"orders"}`) }, 2},
		"time only":       {func(s *backend.DataSourceInstanceSettings) { s.Updated = s.Updated.Add(time.Second) }, 2},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var built int
			manager := countingManager(&built)
			if _, err := manager.Get(t.Context(), savedConnection(nil)); err != nil {
				t.Fatal(err)
			}
			current := savedConnection(c.change)
			got, err := manager.Get(t.Context(), current)
			if err != nil {
				t.Fatal(err)
			}
			if built != c.want {
				t.Errorf("built %d connections, want %d", built, c.want)
			}
			s, ok := got.(backend.DataSourceInstanceSettings)
			if !ok || !sameSettings(&s, current.DataSourceInstanceSettings) {
				t.Error("the connection in use was not built from the current settings")
			}
		})
	}
}

func TestSameSettingsWithoutSettings(t *testing.T) {
	s := savedConnection(nil).DataSourceInstanceSettings
	if !sameSettings(nil, nil) || sameSettings(s, nil) || sameSettings(nil, s) {
		t.Error("missing settings must equal only missing settings")
	}
}
