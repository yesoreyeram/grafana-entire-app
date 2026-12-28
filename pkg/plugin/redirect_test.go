package plugin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// recorder is an upstream that records the credentials it received.
type recorder struct {
	srv          *httptest.Server
	auth, apiKey atomic.Value
	tenant       atomic.Value
	hits         atomic.Int32
}

func newRecorder(t *testing.T) *recorder {
	t.Helper()
	r := &recorder{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.hits.Add(1)
		r.auth.Store(req.Header.Get("Authorization"))
		r.apiKey.Store(req.Header.Get("X-Api-Key"))
		r.tenant.Store(req.Header.Get("X-Tenant"))
		_, _ = w.Write([]byte(`[{"ok":true}]`))
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *recorder) got(v *atomic.Value) string {
	s, _ := v.Load().(string)
	return s
}

// redirector sends every request to target, keeping the path.
func redirector(t *testing.T, target string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A user can type a connection's secret into a parameter. The request then
// carries no recorded credential, so its redirect is followed, but the header
// holding the secret doesn't leave the origin (AUTH-NFR-02).
func TestCrossOriginRedirectDropsHeadersHoldingASecret(t *testing.T) {
	const secret = "tenant-secret"
	for typed, want := range map[string]string{secret: "", "acme": "acme"} {
		t.Run(typed, func(t *testing.T) {
			other := newRecorder(t)
			ds := newDS(t, redirector(t, other.srv.URL).URL, map[string]any{"authType": "none"}, map[string]string{"token": secret})
			ds.source = staticSource{mustManifest(t, `{"name":"demo","queries":[{"id":"q","params":[{"key":"tenant","type":"string"}],
				"request":{"path":"/stats","headers":{"X-Tenant":"${tenant}"}}}]}`)}

			res := run(t, ds, `{"queryId":"q","params":{"tenant":"`+typed+`"}}`)
			if res.Error != nil || other.hits.Load() != 1 {
				t.Fatalf("error = %v, hits = %d; want the redirect followed", res.Error, other.hits.Load())
			}
			if got := other.got(&other.tenant); got != want {
				t.Errorf("X-Tenant at the other host = %q, want %q", got, want)
			}
		})
	}
}

// redirectRefusal is what every user is told about a redirect refused to
// protect a credential: never its URL (SEC-INSP-10).
const redirectRefusal = "upstream request failed: redirect refused"

func TestRedirectLimit(t *testing.T) {
	cases := map[string]struct {
		hops    int
		wantErr bool
	}{
		"three redirects are followed": {maxRedirects, false},
		"a fourth redirect is refused": {maxRedirects + 1, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var n int
				for _, ch := range r.URL.Path {
					if ch == 'r' {
						n++
					}
				}
				if n < c.hops {
					http.Redirect(w, r, r.URL.Path+"r", http.StatusFound)
					return
				}
				_, _ = w.Write([]byte(`[]`))
			}))
			defer srv.Close()
			ds := newDS(t, srv.URL, map[string]any{}, nil)
			ds.source = staticSource{mustManifest(t, `{"name":"demo","queries":[{"id":"q","request":{"path":"/"}}]}`)}

			res := run(t, ds, `{"queryId":"q"}`)
			if c.wantErr != (res.Error != nil) {
				t.Fatalf("error = %v, want error: %v", res.Error, c.wantErr)
			}
			if c.wantErr && !strings.Contains(res.Error.Error(), "too many redirects") {
				t.Fatalf("unexpected error: %v", res.Error)
			}
		})
	}
}

func TestRedirectCarryingSecretToAnotherHostIsRefused(t *testing.T) {
	other := newRecorder(t)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.srv.URL+"/stats?"+r.URL.RawQuery, http.StatusFound)
	}))
	defer origin.Close()
	ds := newDS(t, origin.URL, map[string]any{"authType": "apiKey"}, map[string]string{"apiKey": "query-secret"})
	ds.source = staticSource{mustManifest(t, `{"name":"demo","auth":{"types":["apiKey"],"apiKey":{"in":"query","name":"key"}},
		"queries":[{"id":"q","request":{"path":"/stats"}}]}`)}

	res := run(t, ds, `{"queryId":"q"}`)
	if res.Error == nil || res.Error.Error() != redirectRefusal {
		t.Fatalf("expected the redirect to be refused, got %v", res.Error)
	}
	if strings.Contains(res.Error.Error(), "query-secret") {
		t.Fatalf("error leaks the API key: %v", res.Error)
	}
	if other.hits.Load() != 0 {
		t.Fatal("the other host received the API key")
	}
}

func TestSameOrigin(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"https://api.example.com/a", "https://API.example.com/b?x=1", true},
		{"https://api.example.com", "http://api.example.com", false},
		{"https://api.example.com", "https://api.example.com:8443", false},
		{"https://api.example.com", "https://evil.api.example.com", false},
	}
	for _, c := range cases {
		if got := sameOrigin(mustURL(t, c.a), mustURL(t, c.b)); got != c.want {
			t.Errorf("sameOrigin(%s, %s) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// A Location can carry a credential the request didn't, with only some
// characters escaped, in lower case, or escaped twice; the other host decodes
// them all (AUTH-NFR-09).
func TestRedirectCarryingAnEncodedSecretIsRefused(t *testing.T) {
	const key = "alpha/secret key"
	for name, echoed := range map[string]string{
		"partly encoded":       "%61lpha%2Fsecret%20key",
		"lower case escapes":   "alpha%2fsecret%20key",
		"plus for space":       "alpha%2fsecret+key",
		"encoded twice":        "%2561lpha%252Fsecret%2520key",
		"next to a bad escape": "100%zz-alpha%2fsecret%20key",
	} {
		t.Run(name, func(t *testing.T) {
			other := newRecorder(t)
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", other.srv.URL+"/stats?key="+echoed)
				w.WriteHeader(http.StatusFound)
			}))
			defer origin.Close()
			ds := newDS(t, origin.URL, map[string]any{"authType": "none"}, map[string]string{"apiKey": key})
			ds.source = staticSource{mustManifest(t, echoManifest)}

			res := run(t, ds, `{"queryId":"echo"}`)
			if res.Error == nil || res.Error.Error() != redirectRefusal {
				t.Fatalf("error = %v, want the redirect refused", res.Error)
			}
			if detail := inspectedError(t, ds, `{"queryId":"echo"}`); detail != errSecretInRedirect.Error() {
				t.Fatalf("detail = %q, want the cause without the URL", detail)
			}
			if other.hits.Load() != 0 {
				t.Fatal("the other host received the key")
			}
		})
	}
}

// 307 and 308 repeat the POST body: one with a secret a user typed into a
// parameter must not reach another host, one without is still sent
// (AUTH-NFR-09).
func TestCrossOriginRedirectOfABody(t *testing.T) {
	const secret = `ten"ant-secret`
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		for typed, refused := range map[string]bool{secret: true, "acme": false} {
			t.Run(http.StatusText(status)+"/"+typed, func(t *testing.T) {
				other := newRecorder(t)
				origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					http.Redirect(w, r, other.srv.URL+"/stats", status)
				}))
				defer origin.Close()
				ds := newDS(t, origin.URL, map[string]any{}, map[string]string{"token": secret})
				ds.source = staticSource{mustManifest(t, `{"name":"demo","queries":[{"id":"q","params":[{"key":"tenant","type":"string"}],
					"request":{"method":"POST","path":"/","body":"{\"tenant\":\"${tenant}\"}"}}]}`)}
				query := `{"queryId":"q","params":{"tenant":` + strconv.Quote(typed) + `}}`

				res := run(t, ds, query)
				if !refused {
					if res.Error != nil || other.hits.Load() != 1 {
						t.Fatalf("error = %v, hits = %d; want the redirect followed", res.Error, other.hits.Load())
					}
					return
				}
				if res.Error == nil || res.Error.Error() != redirectRefusal {
					t.Fatalf("error = %v, want the redirect refused", res.Error)
				}
				if detail := inspectedError(t, ds, query); detail != errSecretInReplayedBody.Error() {
					t.Fatalf("detail = %q, want the cause without the URL", detail)
				}
				if other.hits.Load() != 0 {
					t.Fatal("the other host received the body")
				}
			})
		}
	}
}
