// Package access holds the plugin's server-side permission rules. The app's
// registry API and the datasource share them, so the user who may change a
// manifest is also the only user who may run or read its unpublished draft.
package access

import "github.com/grafana/grafana-plugin-sdk-go/backend"

// CanEditRegistry reports whether user may change the manifest registry
// (REG-NFR-04). The plugin context carries the caller's org role, not their
// RBAC permissions; Grafana grants plugins:write on apps to the Admin role by
// default, so only org admins may write. Honoring custom roles that grant
// plugins:write is REG-NFR-06.
func CanEditRegistry(user *backend.User) bool {
	return user != nil && user.Role == "Admin"
}

// CanUseDrafts reports whether a request may run or read a manifest's
// unpublished draft (SEC-FR-09). A draft has not been through the publish
// review, so only registry editors may use it, and only interactively:
// requests without a user, or from alert and recording rules, never do.
func CanUseDrafts(user *backend.User, fromAlert bool) bool {
	return !fromAlert && CanEditRegistry(user)
}

// CanInspect reports whether a request may receive inspect details: what the
// upstream returned, before the frame mapping (SEC-INSP-01). The rule is that
// of drafts: both are unreviewed views that only registry editors may see, and
// only interactively. Every preview of an upstream answer uses this check.
func CanInspect(user *backend.User, fromAlert bool) bool {
	return CanUseDrafts(user, fromAlert)
}
