package plugin

import (
	"context"
	"net/http"
)

// credentialUse notes whether one request carries a credential of its
// connection, so the redirect policy can refuse to follow it anywhere
// (AUTH-SEC-08). buildRequest creates one per request; everything that puts a
// credential into the request records it.
type credentialUse struct {
	carried bool
}

// record notes that the request carries a credential. A nil credentialUse
// ignores it: SQL statements have no redirects to refuse.
func (u *credentialUse) record() {
	if u != nil {
		u.carried = true
	}
}

type credentialUseKey struct{}

func withCredentialUse(ctx context.Context, u *credentialUse) context.Context {
	return context.WithValue(ctx, credentialUseKey{}, u)
}

// carriesCredential reports whether a request carries a credential. A request
// without a record counts as carrying one, and so does any Authorization
// header or user info in the URL, whoever wrote it.
func carriesCredential(req *http.Request) bool {
	use, ok := req.Context().Value(credentialUseKey{}).(*credentialUse)
	return !ok || use == nil || use.carried || req.Header.Get("Authorization") != "" || req.URL.User != nil
}
