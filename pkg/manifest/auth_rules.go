package manifest

import (
	"fmt"
	"strings"
)

// Auth types a manifest may offer (AUTH-FR-01). "none" is always allowed, so a
// connection can be created before credentials are known.
const (
	AuthNone   = "none"
	AuthBasic  = "basic"
	AuthBearer = "bearer"
	AuthAPIKey = "apiKey"
)

var supportedAuthTypes = map[string]bool{AuthNone: true, AuthBasic: true, AuthBearer: true, AuthAPIKey: true}

// AllowsAuth reports whether a connection of this manifest may use the auth
// type (AUTH-FR-02). The backend checks it on every request, so a connection
// saved through the API can't bypass the manifest's choice.
func (m *Manifest) AllowsAuth(authType string) bool {
	if authType == AuthNone {
		return true
	}
	for _, t := range m.Auth.Types {
		if t == authType {
			return true
		}
	}
	return false
}

// AllowedAuthTypes lists the auth types a connection may choose, "none" first.
func (m *Manifest) AllowedAuthTypes() []string {
	out := []string{AuthNone}
	for _, t := range m.Auth.Types {
		if t != AuthNone {
			out = append(out, t)
		}
	}
	return out
}

// APIKeyInQuery reports whether the API key is sent as a query parameter
// rather than a header.
func (a *Auth) APIKeyInQuery() bool {
	return strings.EqualFold(a.APIKey.In, "query")
}

// APIKeyName is the header or query parameter that carries the API key: the
// declared name or the default for its place.
func (a *Auth) APIKeyName() string {
	switch {
	case a.APIKey.Name != "":
		return a.APIKey.Name
	case a.APIKeyInQuery():
		return "api_key"
	default:
		return "X-API-Key"
	}
}

// validateAuth checks auth.types and auth.apiKey. An API key header follows the
// same deny-list as request headers (SEC-FR-04).
func (m *Manifest) validateAuth() error {
	for _, t := range m.Auth.Types {
		if !supportedAuthTypes[t] {
			return fmt.Errorf("auth.types: %s is not supported: use none, basic, bearer or apiKey", quote(t))
		}
	}
	in := strings.ToLower(m.Auth.APIKey.In)
	if in != "" && in != "header" && in != "query" {
		return fmt.Errorf("auth.apiKey.in must be header or query, not %s", quote(m.Auth.APIKey.In))
	}
	if name := m.Auth.APIKey.Name; name != "" && !m.Auth.APIKeyInQuery() {
		if err := CheckHeader(name); err != nil {
			return fmt.Errorf("auth.apiKey.name: %w", err)
		}
	}
	return nil
}
