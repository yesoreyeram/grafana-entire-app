package plugin

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// maxRedirects is how many redirects one request may follow (SEC-FR-07).
const maxRedirects = 3

// maxURLDecodes is how often a redirect's URL is percent-decoded when looking
// for a credential: the destination decodes it once, an app behind it maybe
// again.
const maxURLDecodes = 3

// errTooManyRedirects stops a request at maxRedirects.
var errTooManyRedirects = fmt.Errorf("stopped after %d redirects", maxRedirects)

// errRedirectRefused is wrapped by every redirect refused to protect the
// connection's credentials.
var errRedirectRefused = errors.New("redirect refused")

// errCredentialRedirect stops every redirect of a request that carries a
// credential. It names neither the credential nor the redirect's URL.
var errCredentialRedirect = fmt.Errorf("%w (credential_redirect): the request carries a credential of this connection, "+
	"which is only sent to the address it was entered for; use the address the upstream redirects to", errRedirectRefused)

// errSecretInRedirect stops a redirect to another origin whose URL carries a
// credential, e.g. an API key the upstream echoed into the Location header.
var errSecretInRedirect = fmt.Errorf("%w: it leads to another host and its URL contains a credential of this connection", errRedirectRefused)

// errSecretInReplayedBody stops a 307 or 308 redirect to another origin that
// would send the request body there again with a credential in it.
var errSecretInReplayedBody = fmt.Errorf("%w: it leads to another host and the request body it repeats contains a credential of this connection", errRedirectRefused)

// credentialHeaders always carry credentials and are dropped when a redirect
// leaves the connection's origin, whatever their value.
var credentialHeaders = []string{"Authorization", "Proxy-Authorization", "Cookie"}

// redirectPolicy returns an http.Client CheckRedirect function.
//
// A request that carries a credential follows no redirect, to the same origin
// included (AUTH-SEC-08): on a shared gateway another path, query, method or a
// dropped body can mean another tenant. clientCertificate says the client
// presents a TLS client certificate, which makes every request carry one.
//
// Any other request follows at most maxRedirects redirects. It can still hold
// a credential nobody recorded, such as one a user typed into a parameter or
// one the upstream learned earlier, so on a redirect to another scheme, host
// or port the policy removes the auth headers and every header whose value
// contains one of the connection's credentials (AUTH-NFR-02), and refuses the
// redirect if its URL, in any percent-encoding, or the body it repeats
// contains one (AUTH-NFR-09).
func redirectPolicy(credentials func() []string, clientCertificate bool) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if clientCertificate || carriesCredential(via[0]) {
			return errCredentialRedirect
		}
		if len(via) > maxRedirects {
			return errTooManyRedirects
		}
		if sameOrigin(req.URL, via[0].URL) {
			return nil
		}
		forms := secretForms(credentials())
		if urlContainsForm(req.URL.String(), forms) {
			return errSecretInRedirect
		}
		if err := checkReplayedBody(req, forms); err != nil {
			return err
		}
		dropCredentialHeaders(req.Header, forms)
		return nil
	}
}

// checkReplayedBody refuses a redirected request whose body contains one of
// the forms. Only 307 and 308 redirects repeat the body.
func checkReplayedBody(req *http.Request, forms []string) error {
	if req.GetBody == nil {
		return nil
	}
	body, err := req.GetBody()
	if err != nil {
		return fmt.Errorf("%w: could not check the request body it repeats: %w", errRedirectRefused, err)
	}
	defer func() { _ = body.Close() }()
	b, err := io.ReadAll(body)
	if err != nil {
		return fmt.Errorf("%w: could not check the request body it repeats: %w", errRedirectRefused, err)
	}
	if containsForm(string(b), forms) {
		return errSecretInReplayedBody
	}
	return nil
}

// urlContainsForm reports whether u contains any of the forms as written or
// after decoding, so a credential can't pass with only some characters
// escaped, or escaped in lower case.
func urlContainsForm(u string, forms []string) bool {
	for range maxURLDecodes {
		if containsForm(u, forms) || containsForm(strings.ReplaceAll(u, "+", " "), forms) {
			return true
		}
		decoded := percentDecode(u)
		if decoded == u {
			return false
		}
		u = decoded
	}
	return containsForm(u, forms) || containsForm(strings.ReplaceAll(u, "+", " "), forms)
}

// percentDecode decodes every valid %XX of s and keeps the rest, unlike
// url.PathUnescape, which fails on the first invalid escape.
func percentDecode(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if c, err := hex.DecodeString(s[i+1 : i+3]); err == nil {
				b.WriteByte(c[0])
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// withoutRedirectURL drops the redirect's URL, which http.Client adds to the
// error, when it was refused for a credential: the URL can hold it in an
// encoding that redaction doesn't know.
func withoutRedirectURL(err error) error {
	for _, refused := range []error{errCredentialRedirect, errSecretInRedirect, errSecretInReplayedBody} {
		if errors.Is(err, refused) {
			return refused
		}
	}
	return err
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
