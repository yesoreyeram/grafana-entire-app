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
// connection's secrets (API key headers, secret connection fields in custom
// headers), and refuses the redirect if its URL contains a secret.
func redirectPolicy(secrets func() []string) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		if sameOrigin(req.URL, via[0].URL) {
			return nil
		}
		values := nonEmpty(secrets())
		if containsAny(req.URL.String(), values) {
			return errSecretInRedirect
		}
		dropCredentialHeaders(req.Header, values)
		return nil
	}
}

// sameOrigin compares scheme, host and port; a downgrade from https to http on
// the same host is a different origin.
func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

// dropCredentialHeaders removes the auth headers and any header whose value
// contains a secret.
func dropCredentialHeaders(h http.Header, secrets []string) {
	for _, name := range credentialHeaders {
		h.Del(name)
	}
	for name, vals := range h {
		for _, v := range vals {
			if containsAny(v, secrets) {
				h.Del(name)
				break
			}
		}
	}
}

// containsAny reports whether s contains any of the values, raw or URL-encoded.
func containsAny(s string, values []string) bool {
	for _, v := range values {
		if strings.Contains(s, v) || strings.Contains(s, url.QueryEscape(v)) || strings.Contains(s, url.PathEscape(v)) {
			return true
		}
	}
	return false
}

func nonEmpty(values []string) []string {
	out := values[:0:0]
	for _, v := range values {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}
