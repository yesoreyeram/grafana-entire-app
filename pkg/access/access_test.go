package access

import (
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

func TestCanEditRegistry(t *testing.T) {
	tests := []struct {
		name string
		user *backend.User
		want bool
	}{
		{"no user", nil, false},
		{"viewer", &backend.User{Login: "v", Role: "Viewer"}, false},
		{"editor", &backend.User{Login: "e", Role: "Editor"}, false},
		{"no role", &backend.User{Login: "n"}, false},
		{"role is case sensitive", &backend.User{Login: "a", Role: "admin"}, false},
		{"admin", &backend.User{Login: "a", Role: "Admin"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CanEditRegistry(tt.user); got != tt.want {
				t.Errorf("CanEditRegistry(%+v) = %v, want %v", tt.user, got, tt.want)
			}
		})
	}
}

// Drafts (SEC-FR-09) and inspect details (SEC-INSP-01) have the same rule.
func TestCanUseDraftsAndInspect(t *testing.T) {
	admin := &backend.User{Login: "a", Role: "Admin"}
	tests := []struct {
		name      string
		user      *backend.User
		fromAlert bool
		want      bool
	}{
		{"no user", nil, false, false},
		{"viewer", &backend.User{Login: "v", Role: "Viewer"}, false, false},
		{"editor", &backend.User{Login: "e", Role: "Editor"}, false, false},
		{"admin", admin, false, true},
		{"admin's alert rule", admin, true, false},
		{"alert rule without a user", nil, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CanUseDrafts(tt.user, tt.fromAlert); got != tt.want {
				t.Errorf("CanUseDrafts(%+v, %v) = %v, want %v", tt.user, tt.fromAlert, got, tt.want)
			}
			if got := CanInspect(tt.user, tt.fromAlert); got != tt.want {
				t.Errorf("CanInspect(%+v, %v) = %v, want %v", tt.user, tt.fromAlert, got, tt.want)
			}
		})
	}
}
