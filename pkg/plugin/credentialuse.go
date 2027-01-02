package plugin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/yesoreyeram/grafana-entire-app/pkg/models"
)

// requestCredentials notes what one request carries: the credentials it reads
// and who wrote its Authorization header. buildRequest creates one per request
// and keeps it in the request's context, which redirects inherit.
type requestCredentials struct {
	used          models.UsedSet
	authorization authorizationSource
}

// authorizationSource is the one writer of a request's Authorization header;
// empty while nobody has set it.
type authorizationSource string

const (
	authorizationFromAuth     authorizationSource = "auth"     // Basic or Bearer
	authorizationFromAPIKey   authorizationSource = "apiKey"   // an API key header of that name
	authorizationFromTemplate authorizationSource = "template" // the manifest's own header, which holds no secret
)

// errAuthorizationConflict refuses a request whose Authorization header two
// writers set: one would silently replace the other (AUTH-BIND-12).
var errAuthorizationConflict = errors.New("authorization_conflict: the request's Authorization header is set twice: " +
	"keep it in the manifest's request headers only once, or leave it to this connection's authentication")

// errAuthorizationUnrecorded refuses a request with an Authorization header
// that doesn't come from one of the recorded writers.
var errAuthorizationUnrecorded = fmt.Errorf("%w: the request's Authorization header doesn't come from this connection's authentication", errCredentialUnbound)

var errCredentialUnbound = errors.New("credential_unbound")

type requestCredentialsKey struct{}

func withRequestCredentials(ctx context.Context, c *requestCredentials) context.Context {
	return context.WithValue(ctx, requestCredentialsKey{}, c)
}

// credentialsIn returns what buildRequest noted about a request; nil when the
// request was built another way.
func credentialsIn(req *http.Request) *requestCredentials {
	c, _ := req.Context().Value(requestCredentialsKey{}).(*requestCredentials)
	return c
}

// setHeader sets a header that source renders. It is the only code that sets
// an Authorization header on a request to an upstream; a lint test checks that.
func (c *requestCredentials) setHeader(req *http.Request, source authorizationSource, name, value string) error {
	if strings.EqualFold(name, "Authorization") {
		if c.authorization != "" {
			return errAuthorizationConflict
		}
		c.authorization = source
	}
	req.Header.Set(name, value)
	return nil
}

// checkAuthorization refuses a request whose Authorization header has no
// recorded writer, or not the credential that writer reads. It runs right
// before the request is sent, so code that sets the header without going
// through setHeader and Credential.Use sends nothing (AUTH-BIND-12).
func checkAuthorization(req *http.Request) error {
	if len(req.Header.Values("Authorization")) == 0 {
		return nil
	}
	c := credentialsIn(req)
	if c == nil || !c.authorizationAccounted() {
		return errAuthorizationUnrecorded
	}
	return nil
}

func (c *requestCredentials) authorizationAccounted() bool {
	switch c.authorization {
	case authorizationFromAuth:
		return c.used.Has(models.PositionAuthorization)
	case authorizationFromAPIKey:
		return c.used.Has(models.PositionAuthorizationHeader)
	case authorizationFromTemplate:
		return !c.used.Has(models.PositionAuthorization) && !c.used.Has(models.PositionAuthorizationHeader)
	default:
		return false
	}
}

// carriesCredential reports whether a request carries a credential, so the
// redirect policy can refuse to follow it anywhere (AUTH-SEC-08). A request
// without a record counts as carrying one, and so does any Authorization
// header or user info in the URL, whoever wrote it.
func carriesCredential(req *http.Request) bool {
	c := credentialsIn(req)
	return c == nil || c.used.Carries() || req.Header.Get("Authorization") != "" || req.URL.User != nil
}
