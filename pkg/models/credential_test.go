package models

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const storedValue = "s3cret-value"

func storedCredentials() map[string]Credential {
	s := &PluginSettings{}
	s.SetSecrets(map[string]string{
		"password": storedValue, "token": storedValue, "apiKey": storedValue, "tlsClientKey": storedValue, "config.tenant": storedValue,
	})
	return map[string]Credential{
		"password": s.Password, "token": s.Token, "apiKey": s.APIKey, "tlsClientKey": s.TLSClientKey,
		"config.tenant": s.SecretField("tenant"), "zero": {},
	}
}

// AUTH-BIND-12: each kind of credential goes only where that kind can go.
func TestCredentialPositions(t *testing.T) {
	allowed := map[CredentialPosition][]string{
		PositionAuthorization:           {"password", "token"},
		PositionSQLLogin:                {"password"},
		PositionTLSClientAuth:           {"tlsClientKey"},
		PositionBody:                    {"config.tenant"},
		PositionSQL:                     {"config.tenant"},
		HeaderPosition("X-Key"):         {"apiKey", "config.tenant"},
		HeaderPosition("AUTHORIZATION"): {"apiKey"},
		QueryPosition("key"):            {"apiKey", "config.tenant"},
		"the URL path":                  {},
		"":                              {},
	}
	for pos, keys := range allowed {
		for key, credential := range storedCredentials() {
			t.Run(string(pos)+"/"+key, func(t *testing.T) {
				used := &UsedSet{}
				got, err := credential.Use(used, pos)
				if slices.Contains(keys, key) {
					if err != nil || got != storedValue || !used.Has(pos) || !used.Carries() {
						t.Fatalf("Use() = %q, %v, noted %v; want the value, noted", got, err, used)
					}
					return
				}
				if !errors.Is(err, errCredentialPosition) || got != "" || used.Carries() {
					t.Fatalf("Use() = %q, %v; want the position refused", got, err)
				}
				if strings.Contains(err.Error(), storedValue) {
					t.Errorf("the error quotes the secret: %v", err)
				}
			})
		}
	}
}

func TestCredentialUseNeedsAUsedSet(t *testing.T) {
	got, err := storedCredentials()["token"].Use(nil, PositionAuthorization)
	if !errors.Is(err, errNoUsedSet) || got != "" {
		t.Fatalf("Use(nil) = %q, %v; want it refused", got, err)
	}
}

func TestUsedSet(t *testing.T) {
	var untracked *UsedSet
	if !untracked.Carries() || untracked.Has(PositionAuthorization) {
		t.Error("without a used set, assume a credential is carried and account for none")
	}
	used := &UsedSet{}
	if used.Carries() {
		t.Error("an empty set carries a credential")
	}
	// Basic auth with an empty password is accounted for, but carries no secret.
	if _, err := (&PluginSettings{}).SecretField("unset").Use(used, PositionBody); err != nil {
		t.Fatal(err)
	}
	if used.Carries() || !used.Has(PositionBody) {
		t.Error("an unset credential must be noted and not carried")
	}
}

// AUTH-BIND-12: Use is the only way to a credential's value. A new method or an
// exported field could be another one: read RFC 0009 §6.3 before changing this.
func TestCredentialIsClosed(t *testing.T) {
	c := reflect.TypeFor[Credential]()
	var methods []string
	for m := range reflect.TypeFor[*Credential]().Methods() {
		methods = append(methods, m.Name)
	}
	if want := []string{"Present", "Use"}; !slices.Equal(methods, want) {
		t.Errorf("Credential has the methods %v, want %v", methods, want)
	}
	for f := range c.Fields() {
		if f.IsExported() {
			t.Errorf("Credential exports the field %s", f.Name)
		}
	}
}

func TestRedactionValues(t *testing.T) {
	s := &PluginSettings{Username: "bob"}
	if got := s.RedactionValues(); len(got) != 0 {
		t.Errorf("RedactionValues() without secrets = %q, want none", got)
	}
	s.SetSecrets(map[string]string{
		"password": "pw", "token": "tok", "apiKey": "", "tlsClientKey": "pem", "config.tenant": "acme",
		"tlsCACert": "public", "tlsClientCert": "public",
	})
	got := s.RedactionValues()
	slices.Sort(got)
	// Ym9iOnB3 is base64(bob:pw), which has no padding to drop.
	if want := []string{"Ym9iOnB3", "Ym9iOnB3", "acme", "pem", "pw", "tok"}; !slices.Equal(got, want) {
		t.Errorf("RedactionValues() = %q, want %q", got, want)
	}
}
