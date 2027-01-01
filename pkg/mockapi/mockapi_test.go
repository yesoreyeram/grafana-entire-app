package mockapi

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestNewDataIsDeterministic(t *testing.T) {
	a, b := NewData(), NewData()
	if !reflect.DeepEqual(a, b) {
		t.Fatal("NewData() differs between calls")
	}
	if len(a.Users) != UserCount || len(a.Posts) != UserCount*PostsPerUser || len(a.Todos) != UserCount*TodosPerUser {
		t.Fatalf("sizes = %d users, %d posts, %d todos", len(a.Users), len(a.Posts), len(a.Todos))
	}
	for i, u := range a.Users {
		if u.ID != i+1 || u.Username == "" || u.Address.City == "" || u.Company.Name == "" {
			t.Errorf("user %d is incomplete: %+v", i, u)
		}
	}
}

func TestHandlerLists(t *testing.T) {
	h := NewHandler(NewData())
	tests := []struct {
		target  string
		wantIDs []int
	}{
		{target: "/posts?userId=2&_limit=3", wantIDs: []int{11, 12, 13}},
		{target: "/posts?userId=", wantIDs: firstIDs(UserCount * PostsPerUser)},
		{target: "/todos?userId=1&completed=true", wantIDs: []int{3, 6, 9, 12, 15, 18}},
		{target: "/todos?userId=1&userId=2&completed=false&_limit=4", wantIDs: []int{1, 2, 4, 5}},
		{target: "/todos?userId=2&userId=3&completed=true&_limit=3", wantIDs: []int{21, 24, 27}},
		{target: "/todos?completed=&_limit=2", wantIDs: []int{1, 2}},
		{target: "/todos?userId=99", wantIDs: []int{}},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			rec := get(t, h, http.MethodGet, tt.target)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
			}
			var items []struct {
				ID int `json:"id"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil {
				t.Fatal(err)
			}
			ids := make([]int, 0, len(items))
			for _, it := range items {
				ids = append(ids, it.ID)
			}
			if !reflect.DeepEqual(ids, tt.wantIDs) {
				t.Fatalf("ids = %v, want %v", ids, tt.wantIDs)
			}
		})
	}
}

func firstIDs(n int) []int {
	ids := make([]int, n)
	for i := range ids {
		ids[i] = i + 1
	}
	return ids
}

func TestHandlerResponses(t *testing.T) {
	h := NewHandler(NewData())
	tests := []struct {
		name, method, target string
		wantStatus           int
		wantType             string
	}{
		{name: "users", method: http.MethodGet, target: "/users", wantStatus: http.StatusOK, wantType: "application/json; charset=utf-8"},
		{name: "one user", method: http.MethodGet, target: "/users/1", wantStatus: http.StatusOK, wantType: "application/json; charset=utf-8"},
		{name: "head", method: http.MethodHead, target: "/users/1", wantStatus: http.StatusOK},
		{name: "unknown user", method: http.MethodGet, target: "/users/11", wantStatus: http.StatusNotFound},
		{name: "user id not a number", method: http.MethodGet, target: "/users/abc", wantStatus: http.StatusNotFound},
		{name: "health", method: http.MethodGet, target: "/healthz", wantStatus: http.StatusOK, wantType: "text/plain; charset=utf-8"},
		{name: "bad userId", method: http.MethodGet, target: "/posts?userId=x", wantStatus: http.StatusBadRequest},
		{name: "bad completed", method: http.MethodGet, target: "/todos?completed=maybe", wantStatus: http.StatusBadRequest},
		{name: "zero limit", method: http.MethodGet, target: "/todos?_limit=0", wantStatus: http.StatusBadRequest},
		{name: "limit too large", method: http.MethodGet, target: "/todos?_limit=1001", wantStatus: http.StatusBadRequest},
		{name: "write refused", method: http.MethodPost, target: "/users", wantStatus: http.StatusMethodNotAllowed},
		{name: "unknown path", method: http.MethodGet, target: "/comments", wantStatus: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := get(t, h, tt.method, tt.target)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tt.wantStatus, rec.Body)
			}
			if tt.wantType != "" && rec.Header().Get("Content-Type") != tt.wantType {
				t.Fatalf("Content-Type = %q, want %q", rec.Header().Get("Content-Type"), tt.wantType)
			}
		})
	}
}

func TestOneUserMatchesList(t *testing.T) {
	d := NewData()
	rec := get(t, NewHandler(d), http.MethodGet, "/users/4")
	var u User
	if err := json.Unmarshal(rec.Body.Bytes(), &u); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(u, d.Users[3]) {
		t.Fatalf("/users/4 = %+v, want %+v", u, d.Users[3])
	}
}

func TestSelfSignedTLS(t *testing.T) {
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	if _, err := SelfSignedTLS(nil, now); err == nil {
		t.Fatal("SelfSignedTLS(nil) succeeded")
	}
	cfg, err := SelfSignedTLS([]string{"mockapi", "127.0.0.1"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MinVersion != tls.VersionTLS12 {
		t.Errorf("MinVersion = %x", cfg.MinVersion)
	}
	cert, err := x509.ParseCertificate(cfg.Certificates[0].Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cert.DNSNames, []string{"mockapi"}) || len(cert.IPAddresses) != 1 || !cert.IPAddresses[0].Equal(net.ParseIP("127.0.0.1")) {
		t.Errorf("names = %v, IPs = %v", cert.DNSNames, cert.IPAddresses)
	}
	if !cert.NotBefore.Before(now) || !cert.NotAfter.After(now.Add(certValidity-time.Hour)) {
		t.Errorf("validity %v to %v does not cover %v", cert.NotBefore, cert.NotAfter, now)
	}
	if err := cert.VerifyHostname("mockapi"); err != nil {
		t.Error(err)
	}
}

// The server answers over https with the generated certificate, and Probe
// sees it listening.
func TestServerAndProbe(t *testing.T) {
	cfg, err := SelfSignedTLS([]string{"127.0.0.1"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ln.Addr().String(), cfg, NewHandler(NewData()))
	if srv.ReadHeaderTimeout == 0 || srv.WriteTimeout == 0 {
		t.Fatal("server has unbounded timeouts")
	}
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	defer func() { _ = srv.Close() }()

	if err := Probe(context.Background(), ln.Addr().String(), time.Second); err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	leaf, _ := x509.ParseCertificate(cfg.Certificates[0].Certificate[0])
	pool.AddCert(leaf)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
	resp, err := client.Get("https://" + ln.Addr().String() + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestProbeFailsWhenNothingListens(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	if err := Probe(context.Background(), addr, time.Second); err == nil {
		t.Fatal("Probe() succeeded with nothing listening")
	}
}

func TestHandlerReportsTheDigestOfTheCredential(t *testing.T) {
	h := NewHandler(NewData())
	tests := map[string]struct{ authorization, want string }{
		"bearer token":   {"Bearer abc", "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
		"no credential":  {"", ""},
		"another scheme": {"Basic YWJj", ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/credential", nil)
			req.Header.Set("Authorization", tt.authorization)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			var got Credential
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if rec.Code != http.StatusOK || got.SHA256 != tt.want {
				t.Errorf("status %d, sha256 %q; want 200, %q", rec.Code, got.SHA256, tt.want)
			}
		})
	}
}
