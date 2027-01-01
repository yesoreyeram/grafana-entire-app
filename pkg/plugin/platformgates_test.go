package plugin

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The tests in this file are the phase 0 gates of RFC 0009 that concern Go and
// the plugin SDK (TST-FR-07). The ones about Grafana are in
// tests/platformGates.spec.ts.

// Gate d: nothing in the SDK sends a secret stored under a bound.* key, even
// when Grafana's own auth settings ask for one.
func TestSDKSendsNoBoundSecret(t *testing.T) {
	const canary = "bound-canary"
	var received strings.Builder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.Write(&received); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	secure := map[string]string{}
	for _, key := range []string{"password", "token", "apiKey", "config.tenant", "tlsClientKey", "basicAuthPassword", "httpHeaderValue1"} {
		secure["bound."+key] = canary
	}
	settings := map[string]any{"basicAuth": true, "basicAuthUser": "user", "httpHeaderName1": "X-Extra", "oauthPassThru": true}
	ds := newDS(t, srv.URL, settings, secure)

	if res := run(t, ds, `{"queryId":"raw"}`); res.Error != nil {
		t.Fatalf("query failed: %v", res.Error)
	}
	if received.Len() == 0 {
		t.Fatal("the upstream received no request")
	}
	if strings.Contains(received.String(), canary) {
		t.Errorf("a bound secret was sent:\n%s", received.String())
	}
}

// Gate e: a redirect hop has the context of the request it follows, so
// CheckRedirect sees what was recorded there.
func TestRedirectHopKeepsTheRequestContext(t *testing.T) {
	type key struct{}
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/from" {
					http.Redirect(w, r, "/to", status)
				}
			}))
			defer srv.Close()
			var hops []any
			client := &http.Client{CheckRedirect: func(r *http.Request, _ []*http.Request) error {
				hops = append(hops, r.Context().Value(key{}))
				return nil
			}}
			ctx := context.WithValue(t.Context(), key{}, "recorded")
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/from", strings.NewReader("{}"))
			if err != nil {
				t.Fatal(err)
			}
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			if _, err := io.Copy(io.Discard, res.Body); err != nil {
				t.Fatal(err)
			}
			if len(hops) != 1 || hops[0] != "recorded" {
				t.Errorf("context values at the hops = %v, want one: recorded", hops)
			}
		})
	}
}
