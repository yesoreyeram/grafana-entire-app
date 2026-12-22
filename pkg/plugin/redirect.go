package plugin

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// maxRedirects is how many redirects one request may follow (SEC-FR-07).
const maxRedirects = 3

// errSecretInRedirect stops a redirect to another origin whose URL carries a
// credential, e.g. an API key the upstream echoed into the Location header.
var errSecretInRedirect = errors.New("redirect to another host refused: its URL contains a credential of this connection")

// credentialHeaders always carry credentials and are dropped when a redirect
// leaves the connection's origin, whatever their value.
var credentialHeaders = []string{"Authorization", "Proxy-Authorization", "Cookie"}

// redirectPolicy returns an http.Client CheckRedirect function that follows at
// most maxRedirects redirects and only sends credentials to the origin of the
// first request (AUTH-NFR-02). On a redirect to another scheme, host or port it
// removes the auth headers and every header whose value contains one of the
// connection's credentials (API key headers, secret connection fields in custom
// headers), and refuses the redirect if its URL contains one, including the
// Basic credential the upstream received (AUTH-NFR-09).
func redirectPolicy(credentials func() []string) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		if sameOrigin(req.URL, via[0].URL) {
			return nil
		}
		forms := secretForms(credentials())
		if containsForm(req.URL.String(), forms) {
			return errSecretInRedirect
		}
		dropCredentialHeaders(req.Header, forms)
		return nil
	}
}

// sameOrigin compares scheme, host and port; a downgrade from https to http on
// the same host is a different origin.
func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

// dropCredentialHeaders removes the auth headers and any header whose value
// contains one of the secret forms.
func dropCredentialHeaders(h http.Header, forms []string) {
	for _, name := range credentialHeaders {
		h.Del(name)
	}
	for name, vals := range h {
		for _, v := range vals {
			if containsForm(v, forms) {
				h.Del(name)
				break
			}
		}
	}
}
