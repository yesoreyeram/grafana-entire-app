package plugin

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/yesoreyeram/grafana-entire-app/pkg/mockapi"
)

// The jsonplaceholder sample runs against the local mock API exactly as the
// provisioned e2e connection does: over https with a self-signed certificate
// the connection skips verifying (TST-FR-05). A change to the sample or the
// mock that breaks the e2e data fails here first.
func TestJSONPlaceholderSampleRunsAgainstMockAPI(t *testing.T) {
	tlsConfig, err := mockapi.SelfSignedTLS([]string{"127.0.0.1"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(mockapi.NewHandler(mockapi.NewData()))
	srv.TLS = tlsConfig
	srv.StartTLS()
	defer srv.Close()

	raw, err := os.ReadFile(filepath.Join("..", "..", "src", "samples", "jsonplaceholder.manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	ds := newDS(t, srv.URL, map[string]any{
		"manifest": "jsonplaceholder", "authType": "none", "tlsSkipVerify": true,
		"config": map[string]any{"pageSize": "10"},
	}, nil)
	ds.source = staticSource{mustManifest(t, string(raw))}

	health, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
	if err != nil || health.Status != backend.HealthStatusOk {
		t.Fatalf("CheckHealth() = %+v, %v; want OK", health, err)
	}

	tests := []struct {
		name     string
		query    string
		wantRows int
	}{
		{name: "users", query: `{"queryId":"users"}`, wantRows: mockapi.UserCount},
		{name: "posts of the default user, limited by the page size", query: `{"queryId":"posts"}`, wantRows: mockapi.PostsPerUser},
		{name: "todos limited by the page size", query: `{"queryId":"todos"}`, wantRows: 10},
		{name: "completed todos of two users", query: `{"queryId":"todos","params":{"completed":"true","userId":["1","2"]}}`, wantRows: 10},
		{name: "completed todos of one user", query: `{"queryId":"todos","params":{"completed":"true","userId":["1"]}}`, wantRows: 6},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, ds, tt.query)
			if res.Error != nil {
				t.Fatalf("query error: %v", res.Error)
			}
			if len(res.Frames) != 1 || res.Frames[0].Rows() != tt.wantRows {
				t.Fatalf("got %d frames, want one with %d rows: %+v", len(res.Frames), tt.wantRows, res.Frames)
			}
		})
	}
}
