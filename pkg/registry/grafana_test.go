package registry

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/config"
)

// fakeGrafana serves the app settings and datasource APIs and records writes.
type fakeGrafana struct {
	settings    string
	datasources string
	status      int
	posted      string
	auth        string
}

func (g *fakeGrafana) serve(t *testing.T) context.Context {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.auth = r.Header.Get("Authorization")
		if g.status != 0 {
			w.WriteHeader(g.status)
			return
		}
		switch {
		case r.URL.Path == settingsPath && r.Method == http.MethodGet:
			_, _ = io.WriteString(w, g.settings)
		case r.URL.Path == settingsPath && r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			g.posted = string(b)
		case r.URL.Path == "/api/datasources":
			_, _ = io.WriteString(w, g.datasources)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return config.WithGrafanaConfig(context.Background(), config.NewGrafanaCfg(map[string]string{
		config.AppURL:          srv.URL + "/",
		config.AppClientSecret: "sa-token",
	}))
}

func TestGrafanaAPISettingsRoundTrip(t *testing.T) {
	g := &fakeGrafana{settings: `{"enabled":true,"jsonData":{"registry":{"manifests":{}},"other":1}}`}
	ctx := g.serve(t)
	api := NewGrafanaAPI()
	s, err := api.LoadSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if g.auth != "Bearer sa-token" {
		t.Fatalf("authorization = %q", g.auth)
	}
	if err := api.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	var posted map[string]any
	if err := json.Unmarshal([]byte(g.posted), &posted); err != nil {
		t.Fatal(err)
	}
	if posted["enabled"] != true || posted["jsonData"].(map[string]any)["other"] != float64(1) {
		t.Fatalf("posted %s", g.posted)
	}
}

func TestGrafanaAPIEmptySettings(t *testing.T) {
	g := &fakeGrafana{settings: `{"enabled":true}`}
	s, err := NewGrafanaAPI().LoadSettings(g.serve(t))
	if err != nil || s.JSONData == nil {
		t.Fatalf("settings %+v, err %v", s, err)
	}
}

func TestGrafanaAPIConnectionsUsing(t *testing.T) {
	g := &fakeGrafana{datasources: `[
		{"uid":"a","name":"Prod","type":"yesoreyeram-entire-datasource","jsonData":{"manifest":"demo"}},
		{"uid":"b","name":"Legacy","type":"yesoreyeram-entire-datasource","jsonData":{"manifestRef":"demo@3"}},
		{"uid":"c","name":"Other","type":"yesoreyeram-entire-datasource","jsonData":{"manifest":"other"}},
		{"uid":"d","name":"Prometheus","type":"prometheus","jsonData":{"manifest":"demo"}}]`}
	used, err := NewGrafanaAPI().ConnectionsUsing(g.serve(t), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(used) != 2 || used[0].UID != "a" || used[1].UID != "b" {
		t.Fatalf("used = %+v", used)
	}
}

func TestGrafanaAPIFailures(t *testing.T) {
	g := &fakeGrafana{status: http.StatusForbidden}
	ctx := g.serve(t)
	api := NewGrafanaAPI()
	if _, err := api.LoadSettings(ctx); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("err = %v", err)
	}
	if err := api.SaveSettings(ctx, &Settings{}); err == nil {
		t.Fatal("expected a save failure")
	}
	if _, err := api.ConnectionsUsing(ctx, "demo"); err == nil {
		t.Fatal("expected a listing failure")
	}
	noToken := config.WithGrafanaConfig(context.Background(), config.NewGrafanaCfg(map[string]string{config.AppURL: "http://127.0.0.1:1"}))
	if _, err := api.LoadSettings(noToken); err == nil || !strings.Contains(err.Error(), "service account") {
		t.Fatalf("err = %v", err)
	}
}
