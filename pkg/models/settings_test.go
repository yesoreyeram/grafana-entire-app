package models

import (
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

func TestLoadPluginSettings(t *testing.T) {
	s, err := LoadPluginSettings(backend.DataSourceInstanceSettings{
		URL:      "https://api.example.com",
		JSONData: []byte(`{"manifestRef":"orders@2","username":"bob","config":{"tenant":"acme"}}`),
		DecryptedSecureJSONData: map[string]string{
			"password":     "p",
			"token":        "t",
			"apiKey":       "k",
			"config.extra": "secret",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.URL != "https://api.example.com" || s.Username != "bob" {
		t.Errorf("unexpected URL/username: %+v", s)
	}
	if s.Manifest != "orders@2" {
		t.Errorf("Manifest = %q, want legacy manifestRef fallback", s.Manifest)
	}
	if s.AuthType != "none" {
		t.Errorf("AuthType = %q, want default none", s.AuthType)
	}
	for want, c := range map[string]struct {
		credential Credential
		position   CredentialPosition
	}{
		"p":      {s.Password, PositionAuthorization},
		"t":      {s.Token, PositionAuthorization},
		"k":      {s.APIKey, HeaderPosition("X-Key")},
		"secret": {s.SecretField("extra"), PositionBody},
	} {
		if got, err := c.credential.Use(&UsedSet{}, c.position); err != nil || got != want {
			t.Errorf("Use() = %q, %v; want %q", got, err, want)
		}
	}
	if s.SecretField("missing").Present() {
		t.Error("a field without a secret is Present")
	}
}

func TestLoadPluginSettingsInvalidJSON(t *testing.T) {
	if _, err := LoadPluginSettings(backend.DataSourceInstanceSettings{JSONData: []byte("{")}); err == nil {
		t.Fatal("expected an error for invalid JSON")
	}
}

func TestLoadPluginSettingsSQLFields(t *testing.T) {
	s, err := LoadPluginSettings(backend.DataSourceInstanceSettings{
		JSONData: []byte(`{"host":"db.internal","port":5433,"database":"shop","username":"reader","tlsMode":"disable"}`),
		DecryptedSecureJSONData: map[string]string{
			"password":      "p",
			"tlsCACert":     "ca",
			"tlsClientCert": "cert",
			"tlsClientKey":  "key",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.Host != "db.internal" || s.Port != 5433 || s.Database != "shop" || s.TLSMode != "disable" {
		t.Errorf("unexpected sql fields: %+v", s)
	}
	if s.TLSCACert != "ca" || s.TLSClientCert != "cert" {
		t.Error("TLS certificates not read from secure JSON data")
	}
	if key, err := s.TLSClientKey.Use(&UsedSet{}, PositionTLSClientAuth); err != nil || key != "key" {
		t.Errorf("TLSClientKey.Use() = %q, %v", key, err)
	}
}
