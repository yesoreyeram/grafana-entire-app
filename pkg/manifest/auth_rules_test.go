package manifest

import (
	"slices"
	"testing"
)

func TestAllowsAuth(t *testing.T) {
	m := &Manifest{Auth: Auth{Types: []string{"none", "bearer"}}}
	cases := map[string]bool{"none": true, "bearer": true, "basic": false, "apiKey": false, "": false, "Bearer": false}
	for authType, want := range cases {
		if got := m.AllowsAuth(authType); got != want {
			t.Errorf("AllowsAuth(%q) = %v, want %v", authType, got, want)
		}
	}
	if got := m.AllowedAuthTypes(); !slices.Equal(got, []string{"none", "bearer"}) {
		t.Errorf("AllowedAuthTypes() = %v", got)
	}
	if got := (&Manifest{}).AllowedAuthTypes(); !slices.Equal(got, []string{"none"}) {
		t.Errorf("AllowedAuthTypes() without types = %v", got)
	}
}
