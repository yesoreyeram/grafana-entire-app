package models

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// CredentialPosition is where a credential goes, as RFC 0009 §6.1 names it.
type CredentialPosition string

// The positions without a name of their own. Headers and query parameters
// have one each: see HeaderPosition and QueryPosition.
const (
	PositionAuthorization CredentialPosition = "authorization"   // the Basic or Bearer Authorization header
	PositionBody          CredentialPosition = "body"            // the request body
	PositionSQL           CredentialPosition = "sql"             // a bound parameter of a statement
	PositionSQLLogin      CredentialPosition = "sql-login"       // a database login
	PositionTLSClientAuth CredentialPosition = "tls-client-auth" // the key of a TLS client certificate
)

const (
	headerPrefix = "header:"
	queryPrefix  = "query:"
)

// PositionAuthorizationHeader is the Authorization header filled in by name,
// which only an API key may do.
const PositionAuthorizationHeader CredentialPosition = headerPrefix + "authorization"

// HeaderPosition is the position of a value in the named request header.
func HeaderPosition(name string) CredentialPosition {
	return CredentialPosition(headerPrefix + strings.ToLower(name))
}

// QueryPosition is the position of a value in the named query parameter.
func QueryPosition(name string) CredentialPosition { return CredentialPosition(queryPrefix + name) }

var (
	errCredentialPosition = errors.New("credential_position_refused")
	errNoUsedSet          = errors.New("credential_use_untracked")
)

// credentialUse is one read of a credential.
type credentialUse struct {
	position CredentialPosition
	// stored is false when the connection has no value for the credential, so
	// the request carries nothing of it.
	stored bool
}

// UsedSet notes the credentials one request or statement reads, so the code
// that sends it can tell what it carries. Only Credential.Use adds to it. It
// belongs to one goroutine until the request is sent.
type UsedSet struct {
	uses []credentialUse
}

// Carries reports whether a stored credential was read. A nil set can't tell,
// so it says yes.
func (u *UsedSet) Carries() bool {
	return u == nil || slices.ContainsFunc(u.uses, func(use credentialUse) bool { return use.stored })
}

// Has reports whether a credential was read for the position, stored or not.
func (u *UsedSet) Has(pos CredentialPosition) bool {
	return u != nil && slices.ContainsFunc(u.uses, func(use credentialUse) bool { return use.position == pos })
}

// credentialKind decides the positions a credential can ever have. The zero
// kind has none.
type credentialKind int

const (
	kindPassword credentialKind = iota + 1
	kindToken
	kindAPIKey
	kindField
	kindClientKey
)

func (k credentialKind) allows(pos CredentialPosition) bool {
	named := strings.HasPrefix(string(pos), headerPrefix) || strings.HasPrefix(string(pos), queryPrefix)
	switch k {
	case kindPassword:
		return pos == PositionAuthorization || pos == PositionSQLLogin
	case kindToken:
		return pos == PositionAuthorization
	case kindAPIKey:
		return named
	case kindField:
		return (named && pos != PositionAuthorizationHeader) || pos == PositionBody || pos == PositionSQL
	case kindClientKey:
		return pos == PositionTLSClientAuth
	default:
		return false
	}
}

// Credential is a secret of a connection (AUTH-BIND-12). Its value can't be
// read except through Use, which notes where it goes; a lint test keeps it the
// only method that returns the value.
type Credential struct {
	key   string
	kind  credentialKind
	value string
}

// Present reports whether the connection has a value for the credential.
func (c Credential) Present() bool { return c.value != "" }

// Use returns the value to send at pos and notes that in used. It fails when
// this kind of credential never goes there, or when nobody keeps track. The
// value is empty when none is stored.
func (c Credential) Use(used *UsedSet, pos CredentialPosition) (string, error) {
	if used == nil {
		return "", fmt.Errorf("%w: credential %q was read without noting its use", errNoUsedSet, c.key)
	}
	if !c.kind.allows(pos) {
		return "", fmt.Errorf("%w: credential %q can't be sent as %q", errCredentialPosition, c.key, pos)
	}
	used.uses = append(used.uses, credentialUse{position: pos, stored: c.Present()})
	return c.value, nil
}
